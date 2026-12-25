package providers

import (
	"context"
	"strings"
	"sync"

	onepassword "github.com/1password/onepassword-sdk-go"
)

// opIDLength is the length of a 1Password vault or item ID.
const opIDLength = 26

// opLookupCache caches the metadata that Exists, Set and Delete look up: the vault list, each
// vault's item list, and each item's field names and IDs. It never holds a field value. Any
// write clears it, so a write is visible to the next lookup.
type opLookupCache struct {
	mu         sync.Mutex
	vaults     []onepassword.VaultOverview
	haveVaults bool
	items      map[string][]onepassword.ItemOverview // By vault ID.
	fields     map[string][]opFieldMeta              // By opItemLoc key.
}

// opFieldMeta is the part of an item field used to match a reference: never its value.
type opFieldMeta struct {
	id    string
	title string
	// sshKey marks an SSH key field, which also answers the derived attributes in
	// opSSHKeyAttributes. Only the field type is recorded, never the key or its details.
	sshKey bool
}

// opSSHKeyAttributes are the attributes 1Password's reference resolver derives from an SSH key
// field (as `op read` and `atmos secret get` do). An SSH Key item has no field with these names:
// the values live in the SSH key field's details.
var opSSHKeyAttributes = []string{"public_key", "fingerprint", "key_type"}

// isSSHKeyAttribute reports whether a reference's field segment names a derived SSH key
// attribute (case-insensitive).
func isSSHKeyAttribute(field string) bool {
	for _, attr := range opSSHKeyAttributes {
		if strings.EqualFold(field, attr) {
			return true
		}
	}
	return false
}

// hasField reports whether fields contain the reference's field: by title or ID, or as a derived
// SSH key attribute of an SSH key field. No value is read.
func hasField(fields []opFieldMeta, field string) bool {
	hasSSHKey := false
	for _, f := range fields {
		if fieldMatches(f.title, f.id, field) {
			return true
		}
		hasSSHKey = hasSSHKey || f.sshKey
	}
	return hasSSHKey && isSSHKeyAttribute(field)
}

func (l opItemLoc) key() string { return l.vaultID + "/" + l.itemID }

func (c *opLookupCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.vaults, c.haveVaults, c.items, c.fields = nil, false, nil, nil
}

func (c *opLookupCache) vaultList() ([]onepassword.VaultOverview, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.vaults, c.haveVaults
}

func (c *opLookupCache) setVaultList(vaults []onepassword.VaultOverview) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.vaults, c.haveVaults = vaults, true
}

func (c *opLookupCache) itemList(vaultID string) ([]onepassword.ItemOverview, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	items, ok := c.items[vaultID]
	return items, ok
}

func (c *opLookupCache) setItemList(vaultID string, items []onepassword.ItemOverview) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = map[string][]onepassword.ItemOverview{}
	}
	c.items[vaultID] = items
}

func (c *opLookupCache) itemFields(loc opItemLoc) ([]opFieldMeta, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fields, ok := c.fields[loc.key()]
	return fields, ok
}

// setItemFields caches and returns the item's field metadata.
func (c *opLookupCache) setItemFields(loc opItemLoc, item *onepassword.Item) []opFieldMeta {
	meta := make([]opFieldMeta, len(item.Fields))
	for i := range item.Fields {
		meta[i] = opFieldMeta{
			id:     item.Fields[i].ID,
			title:  item.Fields[i].Title,
			sshKey: item.Fields[i].FieldType == onepassword.ItemFieldTypeSSHKey,
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fields == nil {
		c.fields = map[string][]opFieldMeta{}
	}
	c.fields[loc.key()] = meta
	return meta
}

// looksLikeOPID reports whether a reference segment has the shape of a 1Password ID: 26
// lowercase letters and digits. A title of that shape is still found: lookups that use the
// shortcut fall back to a title search when the ID is not found.
func looksLikeOPID(segment string) bool {
	if len(segment) != opIDLength {
		return false
	}
	for i := 0; i < len(segment); i++ {
		ch := segment[i]
		if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') {
			return false
		}
	}
	return true
}

// resolveVaultID finds a vault's ID by title (case-insensitive) or ID, listing vaults at most
// once per process.
func (c *sdkClient) resolveVaultID(ctx context.Context, api opSDKAPI, vaultQuery string) (string, bool, error) {
	vaults, ok := c.lookups.vaultList()
	if !ok {
		var err error
		if vaults, err = api.ListVaults(ctx); err != nil {
			return "", false, err
		}
		c.lookups.setVaultList(vaults)
	}
	for i := range vaults {
		if strings.EqualFold(vaults[i].Title, vaultQuery) || vaults[i].ID == vaultQuery {
			return vaults[i].ID, true, nil
		}
	}
	return "", false, nil
}

// resolveItemID finds an item's ID within a vault by title (case-insensitive) or ID, listing
// each vault's items at most once per process.
func (c *sdkClient) resolveItemID(ctx context.Context, api opSDKAPI, vaultID, itemQuery string) (string, bool, error) {
	items, ok := c.lookups.itemList(vaultID)
	if !ok {
		var err error
		if items, err = api.ListItems(ctx, vaultID); err != nil {
			return "", false, err
		}
		c.lookups.setItemList(vaultID, items)
	}
	for i := range items {
		if strings.EqualFold(items[i].Title, itemQuery) || items[i].ID == itemQuery {
			return items[i].ID, true, nil
		}
	}
	return "", false, nil
}

// locate returns the vault and item a reference points to. With useIDs, a segment shaped like a
// 1Password ID is used as is, skipping the list request.
func (c *sdkClient) locate(ctx context.Context, api opSDKAPI, ref opReference, useIDs bool) (opItemLoc, bool, error) {
	vaultID, itemID := ref.vault, ref.item
	if !useIDs || !looksLikeOPID(vaultID) {
		id, found, err := c.resolveVaultID(ctx, api, ref.vault)
		if err != nil || !found {
			return opItemLoc{}, false, err
		}
		vaultID = id
	}
	if !useIDs || !looksLikeOPID(itemID) {
		id, found, err := c.resolveItemID(ctx, api, vaultID, ref.item)
		if err != nil || !found {
			return opItemLoc{}, false, err
		}
		itemID = id
	}
	return opItemLoc{vaultID: vaultID, itemID: itemID}, true, nil
}

// fieldsOf returns an item's field metadata, fetching the item at most once per process.
func (c *sdkClient) fieldsOf(ctx context.Context, api opSDKAPI, loc opItemLoc) ([]opFieldMeta, error) {
	if fields, ok := c.lookups.itemFields(loc); ok {
		return fields, nil
	}
	item, err := api.GetItem(ctx, loc.vaultID, loc.itemID)
	if err != nil {
		return nil, err
	}
	return c.lookups.setItemFields(loc, &item), nil
}

// Exists reports whether the field the reference points to exists, WITHOUT returning its value.
// It walks vault → item → field and matches the field by title/ID only; the concealed value is
// never read, and only field names and IDs are cached. A missing vault, item, or field reports
// (false, nil). This satisfies onePasswordExistenceChecker so Has can probe existence without
// resolving (revealing) the secret.
//
// A reference given by vault and item IDs skips the list requests. If such an ID is not found it
// is retried as a title, so a title shaped like an ID still works.
//
// Note: the SDK has no value-less describe API, so fetching the item still transports it over
// the wire; the guarantee is that the plaintext value is never returned to the caller.
func (c *sdkClient) Exists(ctx context.Context, reference string) (bool, error) {
	api, err := c.get(ctx)
	if err != nil {
		return false, err
	}
	ref, err := parseOPReference(reference)
	if err != nil {
		return false, err
	}
	exists, err := c.existsIn(ctx, api, ref, true)
	if (err != nil || !exists) && (looksLikeOPID(ref.vault) || looksLikeOPID(ref.item)) {
		return c.existsIn(ctx, api, ref, false)
	}
	return exists, err
}

func (c *sdkClient) existsIn(ctx context.Context, api opSDKAPI, ref opReference, useIDs bool) (bool, error) {
	loc, found, err := c.locate(ctx, api, ref, useIDs)
	if err != nil || !found {
		return false, err
	}
	fields, err := c.fieldsOf(ctx, api, loc)
	if err != nil {
		return false, err
	}
	return hasField(fields, ref.field), nil
}

// PrefetchExists prepares Exists for many references at once: it lists each vault's items once
// and fetches every needed item of a vault in one GetItems request, caching field names and IDs
// only. A reference it cannot prepare is left for Exists to look up on its own.
func (c *sdkClient) PrefetchExists(ctx context.Context, references []string) error {
	api, err := c.get(ctx)
	if err != nil {
		return err
	}
	vaults, byVault, err := c.uncachedItemsByVault(ctx, api, references)
	if err != nil {
		return err
	}
	for _, vaultID := range vaults {
		items, getErr := api.GetItems(ctx, vaultID, byVault[vaultID])
		if getErr != nil {
			return getErr
		}
		for id := range items {
			item := items[id]
			c.lookups.setItemFields(opItemLoc{vaultID: vaultID, itemID: id}, &item)
		}
	}
	return nil
}

// uncachedItemsByVault locates each reference's item and returns, per vault in first-use order,
// the distinct items whose fields are not cached yet. Unparseable or missing references are
// skipped; Exists reports them.
func (c *sdkClient) uncachedItemsByVault(ctx context.Context, api opSDKAPI, references []string) ([]string, map[string][]string, error) {
	byVault := map[string][]string{}
	var vaults []string
	seen := map[string]bool{}
	for _, reference := range references {
		ref, err := parseOPReference(reference)
		if err != nil {
			continue
		}
		loc, found, err := c.locate(ctx, api, ref, true)
		if err != nil {
			return nil, nil, err
		}
		if !found || seen[loc.key()] {
			continue
		}
		seen[loc.key()] = true
		if _, cached := c.lookups.itemFields(loc); cached {
			continue
		}
		if _, ok := byVault[loc.vaultID]; !ok {
			vaults = append(vaults, loc.vaultID)
		}
		byVault[loc.vaultID] = append(byVault[loc.vaultID], loc.itemID)
	}
	return vaults, byVault, nil
}
