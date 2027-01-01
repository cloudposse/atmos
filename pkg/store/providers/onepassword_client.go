package providers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"

	connect "github.com/1Password/connect-sdk-go/connect"
	connectop "github.com/1Password/connect-sdk-go/onepassword"
	onepassword "github.com/1password/onepassword-sdk-go"

	"github.com/cloudposse/atmos/pkg/store"
)

// opNotFoundMarkers are substrings the native SDK includes in resolve errors for missing
// vaults/items/fields. The SDK surfaces these as plain messages (no typed error), so a
// substring match is the only way to distinguish "not found" from auth/transport failures.
var opNotFoundMarkers = []string{
	"not found",
	"isn't a field",
	"no item",
	"couldn't find",
	"doesn't exist",
	"no matching",
}

// onePasswordClient abstracts the operations the store needs against 1Password, keyed by a
// secret reference ("op://vault/item[/section]/field"). Both the native SDK and 1Password
// Connect satisfy it, and tests inject an in-memory fake. Created items use the API Credential
// category and store the value in a Concealed field named after the reference's field segment.
type onePasswordClient interface {
	// Resolve returns the value the reference points to.
	Resolve(ctx context.Context, reference string) (string, error)
	// Set creates or updates the field the reference points to (creating the item if needed).
	Set(ctx context.Context, reference, value string) error
	// Delete removes the field the reference points to, deleting the item if it becomes empty.
	// It is idempotent: a missing vault/item/field is not an error.
	Delete(ctx context.Context, reference string) error
}

// opSDKAPI is the narrow subset of the native 1Password SDK that sdkClient depends on. It exists
// so sdkClient operates against an interface, letting tests inject an in-memory fake instead of
// the WASM-backed *onepassword.Client. The production adapter (sdkAPIAdapter) delegates to the
// real client's nested API (Secrets/Vaults/Items).
type opSDKAPI interface {
	Resolve(ctx context.Context, reference string) (string, error)
	// ResolveAll resolves every reference in one SDK request. It returns the values that
	// resolved, a per-reference error for each that did not, and an error when the whole
	// request failed.
	ResolveAll(ctx context.Context, references []string) (map[string]string, map[string]error, error)
	ListVaults(ctx context.Context) ([]onepassword.VaultOverview, error)
	ListItems(ctx context.Context, vaultID string) ([]onepassword.ItemOverview, error)
	GetItem(ctx context.Context, vaultID, itemID string) (onepassword.Item, error)
	PutItem(ctx context.Context, item *onepassword.Item) error
	CreateItem(ctx context.Context, params *onepassword.ItemCreateParams) error
	DeleteItem(ctx context.Context, vaultID, itemID string) error
}

// sdkAPIAdapter adapts the native *onepassword.Client to opSDKAPI by flattening its nested API.
type sdkAPIAdapter struct {
	client *onepassword.Client
}

func (a sdkAPIAdapter) Resolve(ctx context.Context, reference string) (string, error) {
	return a.client.Secrets().Resolve(ctx, reference)
}

func (a sdkAPIAdapter) ResolveAll(ctx context.Context, references []string) (map[string]string, map[string]error, error) {
	resp, err := a.client.Secrets().ResolveAll(ctx, references)
	if err != nil {
		return nil, nil, err
	}
	values, errs := splitResolveAllResponses(resp.IndividualResponses)
	return values, errs, nil
}

// splitResolveAllResponses separates the SDK's per-reference responses into resolved values and
// per-reference errors. Missing vaults, items, sections and fields map to
// store.ErrOnePasswordNotFound, the same error a single Resolve returns for them.
func splitResolveAllResponses(
	responses map[string]onepassword.Response[onepassword.ResolvedReference, onepassword.ResolveReferenceError],
) (map[string]string, map[string]error) {
	values := make(map[string]string, len(responses))
	errs := map[string]error{}
	for ref, resp := range responses {
		switch {
		case resp.Error != nil:
			errs[ref] = resolveReferenceError(resp.Error.Type)
		case resp.Content != nil:
			values[ref] = resp.Content.Secret
		default:
			errs[ref] = fmt.Errorf("%w: empty response", store.ErrOnePasswordBatchReference)
		}
	}
	return values, errs
}

// resolveReferenceError maps an SDK batch error type to the error Atmos reports for it.
func resolveReferenceError(kind onepassword.ResolveReferenceErrorTypes) error {
	switch kind {
	case onepassword.ResolveReferenceErrorTypeVariantFieldNotFound,
		onepassword.ResolveReferenceErrorTypeVariantItemNotFound,
		onepassword.ResolveReferenceErrorTypeVariantVaultNotFound,
		onepassword.ResolveReferenceErrorTypeVariantNoMatchingSections:
		return store.ErrOnePasswordNotFound
	default:
		return fmt.Errorf("%w: %s", store.ErrOnePasswordBatchReference, kind)
	}
}

func (a sdkAPIAdapter) ListVaults(ctx context.Context) ([]onepassword.VaultOverview, error) {
	return a.client.Vaults().List(ctx)
}

func (a sdkAPIAdapter) ListItems(ctx context.Context, vaultID string) ([]onepassword.ItemOverview, error) {
	return a.client.Items().List(ctx, vaultID)
}

func (a sdkAPIAdapter) GetItem(ctx context.Context, vaultID, itemID string) (onepassword.Item, error) {
	return a.client.Items().Get(ctx, vaultID, itemID)
}

func (a sdkAPIAdapter) PutItem(ctx context.Context, item *onepassword.Item) error {
	_, err := a.client.Items().Put(ctx, *item)
	return err
}

func (a sdkAPIAdapter) CreateItem(ctx context.Context, params *onepassword.ItemCreateParams) error {
	_, err := a.client.Items().Create(ctx, *params)
	return err
}

func (a sdkAPIAdapter) DeleteItem(ctx context.Context, vaultID, itemID string) error {
	return a.client.Items().Delete(ctx, vaultID, itemID)
}

// sdkClient resolves references via the native 1Password SDK using a service-account token.
// The underlying client embeds a WASM core that is expensive to initialize, so it is built
// lazily on first use. Tests pre-seed api to bypass the WASM build entirely.
//
// Resolved values and not-found results are cached per reference for the life of the process,
// so each reference costs at most one SDK request. Prefetch fills the cache for many references
// with a single ResolveAll request, and a single lookup is sent as a one-reference ResolveAll,
// which costs half the quota of Secrets().Resolve. One client is shared per token across the
// process (see opClientPool).
type sdkClient struct {
	token string

	once    sync.Once
	api     opSDKAPI
	initErr error
	// failed is set when initialization fails, so opClientPool replaces this client.
	failed atomic.Bool

	cacheMu sync.Mutex
	cache   map[string]opResolved
}

// opResolved is a cached Resolve result: a value, or store.ErrOnePasswordNotFound.
type opResolved struct {
	value string
	err   error
}

func newSDKClient(token string) *sdkClient {
	return &sdkClient{token: token}
}

// get lazily builds the underlying SDK API. When api is already set (tests), the build is skipped.
func (c *sdkClient) get(ctx context.Context) (opSDKAPI, error) {
	c.once.Do(func() {
		if c.api != nil {
			return
		}
		client, err := onepassword.NewClient(
			ctx,
			onepassword.WithServiceAccountToken(c.token),
			onepassword.WithIntegrationInfo(opIntegrationName, opIntegrationVersion),
		)
		if err != nil {
			c.initErr = err
			c.failed.Store(true)
			return
		}
		c.api = sdkAPIAdapter{client: client}
	})
	if c.initErr != nil {
		return nil, fmt.Errorf("%w: %w", store.ErrOnePasswordClientInit, c.initErr)
	}
	return c.api, nil
}

// Resolve returns the value the reference points to. A cache miss is sent as a one-reference
// ResolveAll; when that does not settle it (an error other than not-found), the reference is
// resolved with Secrets().Resolve so the error is the same as before batching. That second
// request is deliberate: ResolveAll reports only an error type (e.g. tooManyItems), never the
// message Secrets().Resolve returns, and #3938 step 5 requires today's message for a failing
// reference. Not-found results are cached and cost nothing further; any other error fails the
// `!secret` that used it and so ends the command, which pays this cost once.
func (c *sdkClient) Resolve(ctx context.Context, reference string) (string, error) {
	// A TOTP code expires, so it is resolved afresh every time instead of being cached.
	if isOPTOTP(reference) {
		return c.resolveCurrent(ctx, reference)
	}
	if cached, ok := c.cached(reference); ok {
		return cached.value, cached.err
	}
	if c.Prefetch(ctx, []string{reference}) == nil {
		if cached, ok := c.cached(reference); ok {
			return cached.value, cached.err
		}
	}
	value, err := c.resolveCurrent(ctx, reference)
	if err != nil {
		if errors.Is(err, store.ErrOnePasswordNotFound) {
			c.remember(reference, opResolved{err: store.ErrOnePasswordNotFound})
		}
		return "", err
	}
	c.remember(reference, opResolved{value: value})
	return value, nil
}

// resolveCurrent reads the reference with Secrets().Resolve, the request whose error message a
// failing reference has always reported. Nothing is cached.
func (c *sdkClient) resolveCurrent(ctx context.Context, reference string) (string, error) {
	api, err := c.get(ctx)
	if err != nil {
		return "", err
	}
	value, err := api.Resolve(ctx, reference)
	if err != nil {
		if isOPNotFound(err.Error()) {
			return "", store.ErrOnePasswordNotFound
		}
		return "", err
	}
	return value, nil
}

// Exists reports whether the field the reference points to exists, WITHOUT returning its value.
// It walks vault → item → field using the same listing/get helpers as Set/Delete and matches the
// field by title/ID only; the concealed value is never read. A missing vault, item, or field
// reports (false, nil). This satisfies onePasswordExistenceChecker so Has can probe existence
// without resolving (revealing) the secret.
//
// Note: the SDK has no value-less describe API, so GetItem still transports the item over the
// wire; the guarantee is that the plaintext value is never returned to the caller.
func (c *sdkClient) Exists(ctx context.Context, reference string) (bool, error) {
	api, err := c.get(ctx)
	if err != nil {
		return false, err
	}
	ref, err := parseOPReference(reference)
	if err != nil {
		return false, err
	}
	vaultID, found, err := c.resolveVaultID(ctx, api, ref.vault)
	if err != nil || !found {
		return false, err
	}
	itemID, found, err := c.resolveItemID(ctx, api, vaultID, ref.item)
	if err != nil || !found {
		return false, err
	}
	item, err := api.GetItem(ctx, vaultID, itemID)
	if err != nil {
		return false, err
	}
	return indexOfSDKField(item.Fields, ref.field) >= 0, nil
}

func (c *sdkClient) Set(ctx context.Context, reference, value string) error {
	defer c.forgetValues()
	api, err := c.get(ctx)
	if err != nil {
		return err
	}
	ref, err := parseOPReference(reference)
	if err != nil {
		return err
	}

	vaultID, found, err := c.resolveVaultID(ctx, api, ref.vault)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: vault %q", store.ErrOnePasswordNotFound, ref.vault)
	}

	itemID, found, err := c.resolveItemID(ctx, api, vaultID, ref.item)
	if err != nil {
		return err
	}
	if !found {
		return c.createItem(ctx, api, vaultID, ref, value)
	}
	return c.updateField(ctx, api, opItemLoc{vaultID: vaultID, itemID: itemID}, ref.field, value)
}

func (c *sdkClient) createItem(ctx context.Context, api opSDKAPI, vaultID string, ref opReference, value string) error {
	params := onepassword.ItemCreateParams{
		VaultID:  vaultID,
		Title:    ref.item,
		Category: onepassword.ItemCategoryAPICredentials,
		Fields: []onepassword.ItemField{{
			Title:     ref.field,
			FieldType: onepassword.ItemFieldTypeConcealed,
			Value:     value,
		}},
	}
	return api.CreateItem(ctx, &params)
}

func (c *sdkClient) updateField(ctx context.Context, api opSDKAPI, loc opItemLoc, field, value string) error {
	item, err := api.GetItem(ctx, loc.vaultID, loc.itemID)
	if err != nil {
		return err
	}
	if idx := indexOfSDKField(item.Fields, field); idx >= 0 {
		item.Fields[idx].Value = value
	} else {
		item.Fields = append(item.Fields, onepassword.ItemField{
			Title:     field,
			FieldType: onepassword.ItemFieldTypeConcealed,
			Value:     value,
		})
	}
	return api.PutItem(ctx, &item)
}

func (c *sdkClient) Delete(ctx context.Context, reference string) error {
	defer c.forgetValues()
	api, err := c.get(ctx)
	if err != nil {
		return err
	}
	ref, err := parseOPReference(reference)
	if err != nil {
		return err
	}
	// A missing vault or item means there is nothing to delete (idempotent).
	vaultID, found, err := c.resolveVaultID(ctx, api, ref.vault)
	if err != nil || !found {
		return err
	}
	itemID, found, err := c.resolveItemID(ctx, api, vaultID, ref.item)
	if err != nil || !found {
		return err
	}
	return c.deleteItemField(ctx, api, opItemLoc{vaultID: vaultID, itemID: itemID}, ref.field)
}

func (c *sdkClient) deleteItemField(ctx context.Context, api opSDKAPI, loc opItemLoc, field string) error {
	item, err := api.GetItem(ctx, loc.vaultID, loc.itemID)
	if err != nil {
		return err
	}
	idx := indexOfSDKField(item.Fields, field)
	if idx < 0 {
		return nil // field absent: idempotent.
	}
	item.Fields = append(item.Fields[:idx], item.Fields[idx+1:]...)
	if len(item.Fields) == 0 {
		return api.DeleteItem(ctx, loc.vaultID, loc.itemID)
	}
	return api.PutItem(ctx, &item)
}

// resolveVaultID finds a vault's ID by title (case-insensitive) or ID.
func (c *sdkClient) resolveVaultID(ctx context.Context, api opSDKAPI, vaultQuery string) (string, bool, error) {
	vaults, err := api.ListVaults(ctx)
	if err != nil {
		return "", false, err
	}
	for i := range vaults {
		if strings.EqualFold(vaults[i].Title, vaultQuery) || vaults[i].ID == vaultQuery {
			return vaults[i].ID, true, nil
		}
	}
	return "", false, nil
}

// resolveItemID finds an item's ID within a vault by title (case-insensitive) or ID.
func (c *sdkClient) resolveItemID(ctx context.Context, api opSDKAPI, vaultID, itemQuery string) (string, bool, error) {
	items, err := api.ListItems(ctx, vaultID)
	if err != nil {
		return "", false, err
	}
	for i := range items {
		if strings.EqualFold(items[i].Title, itemQuery) || items[i].ID == itemQuery {
			return items[i].ID, true, nil
		}
	}
	return "", false, nil
}

// opItemLoc identifies a resolved 1Password item by vault and item ID.
type opItemLoc struct {
	vaultID string
	itemID  string
}

// indexOfSDKField returns the index of the native-SDK field whose title or ID matches, or -1.
func indexOfSDKField(fields []onepassword.ItemField, field string) int {
	for i := range fields {
		if fieldMatches(fields[i].Title, fields[i].ID, field) {
			return i
		}
	}
	return -1
}

// connectClient resolves references against a 1Password Connect server. Connect has no native
// reference resolver, so the `op://vault/item[/section]/field` reference is parsed and resolved
// via the item/field REST API.
type connectClient struct {
	client connect.Client
}

func newConnectClient(host, token string) *connectClient {
	return &connectClient{client: connect.NewClientWithUserAgent(host, token, opIntegrationName+"/"+opIntegrationVersion)}
}

func (c *connectClient) Resolve(_ context.Context, reference string) (string, error) {
	ref, err := parseOPReference(reference)
	if err != nil {
		return "", err
	}

	opItem, err := c.client.GetItem(ref.item, ref.vault)
	if err != nil {
		if isOPNotFound(err.Error()) {
			return "", store.ErrOnePasswordNotFound
		}
		return "", err
	}

	for _, f := range opItem.Fields {
		if f != nil && fieldMatches(f.Label, f.ID, ref.field) {
			return f.Value, nil
		}
	}
	return "", store.ErrOnePasswordNotFound
}

// Exists reports whether the field the reference points to exists, WITHOUT returning its value.
// It fetches the item and matches the field by label/ID only; the concealed value is never read.
// A not-found vault/item, or a missing field, reports (false, nil). This satisfies
// onePasswordExistenceChecker so Has can probe existence without resolving (revealing) the secret.
//
// Note: Connect has no value-less describe API, so GetItem still transports the item over the
// wire; the guarantee is that the plaintext value is never returned to the caller.
func (c *connectClient) Exists(_ context.Context, reference string) (bool, error) {
	ref, err := parseOPReference(reference)
	if err != nil {
		return false, err
	}
	opItem, err := c.client.GetItem(ref.item, ref.vault)
	if err != nil {
		if isOPNotFound(err.Error()) {
			return false, nil
		}
		return false, err
	}
	for _, f := range opItem.Fields {
		if f != nil && fieldMatches(f.Label, f.ID, ref.field) {
			return true, nil
		}
	}
	return false, nil
}

func (c *connectClient) Set(_ context.Context, reference, value string) error {
	ref, err := parseOPReference(reference)
	if err != nil {
		return err
	}

	item, err := c.client.GetItem(ref.item, ref.vault)
	if err != nil {
		if isOPNotFound(err.Error()) {
			return c.createItem(ref, value)
		}
		return err
	}

	for _, f := range item.Fields {
		if f != nil && fieldMatches(f.Label, f.ID, ref.field) {
			f.Value = value
			_, err = c.client.UpdateItem(item, ref.vault)
			return err
		}
	}
	item.Fields = append(item.Fields, &connectop.ItemField{
		Label: ref.field,
		Type:  connectop.FieldTypeConcealed,
		Value: value,
	})
	_, err = c.client.UpdateItem(item, ref.vault)
	return err
}

func (c *connectClient) createItem(ref opReference, value string) error {
	vaultID, err := c.resolveVaultID(ref.vault)
	if err != nil {
		return err
	}
	item := &connectop.Item{
		Title:    ref.item,
		Vault:    connectop.ItemVault{ID: vaultID},
		Category: connectop.ApiCredential,
		Fields: []*connectop.ItemField{{
			Label: ref.field,
			Type:  connectop.FieldTypeConcealed,
			Value: value,
		}},
	}
	_, err = c.client.CreateItem(item, ref.vault)
	return err
}

func (c *connectClient) Delete(_ context.Context, reference string) error {
	ref, err := parseOPReference(reference)
	if err != nil {
		return err
	}

	item, err := c.client.GetItem(ref.item, ref.vault)
	if err != nil {
		if isOPNotFound(err.Error()) {
			return nil // idempotent.
		}
		return err
	}

	idx := -1
	for i, f := range item.Fields {
		if f != nil && fieldMatches(f.Label, f.ID, ref.field) {
			idx = i
			break
		}
	}
	if idx == -1 {
		return nil // field absent: idempotent.
	}
	item.Fields = append(item.Fields[:idx], item.Fields[idx+1:]...)
	if len(item.Fields) == 0 {
		return c.client.DeleteItem(item, ref.vault)
	}
	_, err = c.client.UpdateItem(item, ref.vault)
	return err
}

// resolveVaultID resolves a Connect vault query (title or UUID) to its UUID, needed when
// creating an item.
func (c *connectClient) resolveVaultID(vaultQuery string) (string, error) {
	if v, err := c.client.GetVault(vaultQuery); err == nil {
		return v.ID, nil
	}
	v, err := c.client.GetVaultByTitle(vaultQuery)
	if err != nil {
		return "", fmt.Errorf("%w: vault %q: %w", store.ErrOnePasswordNotFound, vaultQuery, err)
	}
	return v.ID, nil
}

// opReference is an `op://vault/item[/section]/field` reference split into its addressing parts.
type opReference struct {
	vault string
	item  string
	field string
}

// parseOPReference splits an `op://vault/item[/section]/field` reference. The optional section
// segment is not needed for field lookup (fields are matched by label/ID) and is ignored.
func parseOPReference(reference string) (opReference, error) {
	trimmed := strings.TrimPrefix(reference, opReferenceScheme)
	parts := strings.Split(trimmed, "/")
	if len(parts) < 3 || len(parts) > 4 {
		return opReference{}, fmt.Errorf("%w: %q", store.ErrOnePasswordInvalidReference, reference)
	}
	for _, p := range parts {
		if strings.TrimSpace(p) == "" {
			return opReference{}, fmt.Errorf("%w: %q", store.ErrOnePasswordInvalidReference, reference)
		}
	}
	// parts is [vault, item, field] or [vault, item, section, field]; the field is always last.
	return opReference{vault: parts[0], item: parts[1], field: parts[len(parts)-1]}, nil
}

// fieldMatches reports whether a field's label or ID matches the reference's field segment.
func fieldMatches(label, id, field string) bool {
	return strings.EqualFold(label, field) || strings.EqualFold(id, field)
}

// isOPTOTP reports whether the reference asks for the item's generated one-time code. The
// secret reference syntax spells that `?attribute=totp` or `?attribute=otp`. The code changes
// every period, so it is never cached or batched.
func isOPTOTP(reference string) bool {
	i := strings.IndexByte(reference, '?')
	if i < 0 {
		return false
	}
	query, err := url.ParseQuery(reference[i+1:])
	if err != nil {
		return false
	}
	attribute := strings.ToLower(query.Get("attribute"))
	return attribute == "totp" || attribute == "otp"
}

// isOPNotFound reports whether a 1Password error message indicates a missing vault/item/field.
func isOPNotFound(message string) bool {
	lower := strings.ToLower(message)
	for _, marker := range opNotFoundMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
