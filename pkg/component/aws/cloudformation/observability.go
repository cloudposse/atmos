package cloudformation

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/data"
	"github.com/cloudposse/atmos/pkg/perf"
)

// nestedStackResourceType is the resource type a nested stack shows up as in
// its parent's ListStackResources output.
const nestedStackResourceType = "AWS::CloudFormation::Stack"

// maxNestedStackDepth bounds tree/logs' recursion into nested stacks, as a
// defensive guard against unexpectedly deep (or, in principle, cyclic) nesting.
const maxNestedStackDepth = 10

// stackNode is one stack in the nested-stack tree: its own name plus every
// child (nested) stack discovered under it.
type stackNode struct {
	// StackName is the identifier used for API calls: the stack name for the root, and the
	// nested stack's ARN for a child (that is how CloudFormation reports its physical ID).
	StackName string
	// LogicalID is the nested stack's logical resource ID in its parent. Empty for the root.
	LogicalID string
	Children  []*stackNode
}

// label is the human-readable name of the node: the stack name for the root, and the logical
// resource ID with the nested stack's name for a child. The ARN stays out of the display; it is
// only the API identifier.
func (n *stackNode) label() string {
	name := stackNameFromID(n.StackName)
	if n.LogicalID == "" || n.LogicalID == name {
		return name
	}
	return fmt.Sprintf("%s (%s)", n.LogicalID, name)
}

// stackNameFromID returns the stack name from a stack ARN
// (arn:aws:cloudformation:<region>:<account>:stack/<name>/<guid>), or id unchanged when it is
// already a bare name.
func stackNameFromID(id string) string {
	if !strings.HasPrefix(id, "arn:") {
		return id
	}
	_, resource, found := strings.Cut(id, ":stack/")
	if !found {
		return id
	}
	name, _, _ := strings.Cut(resource, "/")
	if name == "" {
		return id
	}
	return name
}

// buildStackTree walks a stack's resources, recursing into every nested stack
// (AWS::CloudFormation::Stack resources) up to maxNestedStackDepth.
func buildStackTree(ctx context.Context, client CloudFormationClient, stackName string) (*stackNode, error) {
	return buildStackSubtree(ctx, client, stackName, "", 0)
}

// buildStackSubtree is buildStackTree for one node, recording the node's logical ID in its parent.
func buildStackSubtree(ctx context.Context, client CloudFormationClient, stackName, logicalID string, depth int) (*stackNode, error) {
	defer perf.Track(nil, "cloudformation.buildStackTree")()

	node := &stackNode{StackName: stackName, LogicalID: logicalID}
	if depth >= maxNestedStackDepth {
		return node, nil
	}

	resources, err := listAllStackResources(ctx, client, stackName)
	if err != nil {
		return nil, err
	}

	for i := range resources {
		r := &resources[i]
		if stringValue(r.ResourceType) != nestedStackResourceType {
			continue
		}
		childID := stringValue(r.PhysicalResourceId)
		if childID == "" {
			// Nested stack not yet created (still IN_PROGRESS) — nothing to recurse into yet.
			continue
		}
		child, err := buildStackSubtree(ctx, client, childID, stringValue(r.LogicalResourceId), depth+1)
		if err != nil {
			return nil, err
		}
		node.Children = append(node.Children, child)
	}
	return node, nil
}

// listAllStackResources fetches every resource for a stack, paginating through NextToken.
func listAllStackResources(ctx context.Context, client CloudFormationClient, stackName string) ([]cfntypes.StackResourceSummary, error) {
	var resources []cfntypes.StackResourceSummary
	var nextToken *string
	for {
		out, err := client.ListStackResources(ctx, &cloudformation.ListStackResourcesInput{
			StackName: awsString(stackName),
			NextToken: nextToken,
		})
		if err != nil {
			return nil, fmt.Errorf(errWrapFmt, errUtils.ErrAwsCloudFormationAPICallFailed, err)
		}
		resources = append(resources, out.StackResourceSummaries...)
		if stringValue(out.NextToken) == "" {
			return resources, nil
		}
		nextToken = out.NextToken
	}
}

// listAllStackEvents fetches a stack's complete history, oldest-first like the watch poller.
// Event IDs suppress overlapping pages; events without IDs must not hide one another.
func listAllStackEvents(ctx context.Context, client CloudFormationClient, stackName string) ([]cfntypes.StackEvent, error) {
	defer perf.Track(nil, "cloudformation.listAllStackEvents")()

	var events []cfntypes.StackEvent
	var nextToken *string
	for {
		out, err := client.DescribeStackEvents(ctx, &cloudformation.DescribeStackEventsInput{
			StackName: awsString(stackName),
			NextToken: nextToken,
		})
		if err != nil {
			return nil, fmt.Errorf(errWrapFmt, errUtils.ErrAwsCloudFormationAPICallFailed, err)
		}
		events = append(events, out.StackEvents...)
		if stringValue(out.NextToken) == "" {
			break
		}
		nextToken = out.NextToken
	}

	// Reverse the entire newest-first history, preserving the existing per-stack tie order.
	slices.Reverse(events)
	seen := map[string]bool{}
	unique := events[:0]
	for i := range events {
		id := stringValue(events[i].EventId)
		if id != "" {
			if seen[id] {
				continue
			}
			seen[id] = true
		}
		unique = append(unique, events[i])
	}
	return unique, nil
}

// flattenStackNames returns every stack name in a tree (the root and every
// descendant), depth-first.
func flattenStackNames(node *stackNode) []string {
	names := []string{node.StackName}
	for _, child := range node.Children {
		names = append(names, flattenStackNames(child)...)
	}
	return names
}

// renderStackTree writes an indented tree of a stack and its nested stacks.
func renderStackTree(node *stackNode, prefix string) {
	_ = data.Writeln(prefix + node.label())
	renderStackTreeChildren(node.Children, prefix)
}

// renderStackTreeChildren renders every descendant of a node with the
// appropriate ├─/└─ branch glyph and continuation prefix at every depth,
// recursing into each child's own children the same way — not just one level
// deep, which would leave grandchildren+ printed as bare lines with no
// branch glyph.
func renderStackTreeChildren(children []*stackNode, prefix string) {
	for i, child := range children {
		branch := "├─ "
		nextPrefix := prefix + "│  "
		if i == len(children)-1 {
			branch = "└─ "
			nextPrefix = prefix + "   "
		}
		_ = data.Writeln(prefix + branch + child.label())
		renderStackTreeChildren(child.Children, nextPrefix)
	}
}

// runTree renders the nested-stack dependency tree for a component.
func runTree(ctx context.Context, client CloudFormationClient, stackName string, summary map[string]any) (map[string]any, error) {
	root, err := buildStackTree(ctx, client, stackName)
	if err != nil {
		return summary, err
	}
	summary["tree"] = root
	renderStackTree(root, "")
	return summary, nil
}

// logsOptions carries the logs-specific flags (--chart, --follow) through to
// runLogs. --chart and --follow are mutually exclusive, rejected at the flag
// layer (validateLogsFollowChart).
type logsOptions struct {
	Chart  bool
	Follow bool
}

// runLogs renders the combined event log for a stack and every nested stack
// beneath it, sorted chronologically. Chart renders a lightweight per-resource
// timeline instead of a flat chronological list. Follow continuously tails new
// events instead of returning after one pass.
func runLogs(ctx context.Context, client CloudFormationClient, stackName string, opts logsOptions, summary map[string]any) (map[string]any, error) {
	root, err := buildStackTree(ctx, client, stackName)
	if err != nil {
		return summary, err
	}
	names := flattenStackNames(root)

	if opts.Follow {
		return followLogs(ctx, client, stackName, names, summary)
	}

	var allEvents []cfntypes.StackEvent
	for _, name := range names {
		events, err := listAllStackEvents(ctx, client, name)
		if err != nil {
			return summary, err
		}
		allEvents = append(allEvents, events...)
	}
	// SliceStable (not Slice): preserves the per-nested-stack API order for events
	// with equal timestamps, so the flat log and resource timeline render
	// deterministically instead of varying whenever the API returns equal-timestamp
	// events in a different order across runs.
	sort.SliceStable(allEvents, func(i, j int) bool {
		return timeValue(allEvents[i].Timestamp).Before(timeValue(allEvents[j].Timestamp))
	})
	summary["event_count"] = len(allEvents)

	if opts.Chart {
		renderEventChart(allEvents)
		return summary, nil
	}
	for i := range allEvents {
		writeLogLine(&allEvents[i])
	}
	return summary, nil
}

// writeLogLine renders one stack event on the data channel (stdout) — unlike
// printStackEvent (watch's UI/stderr channel), logs is a pipeable data command
// per docs/io-and-ui-output.md, so even FAILED events stay on stdout rather than
// splitting across channels.
func writeLogLine(event *cfntypes.StackEvent) {
	line, _ := formatStackEventLine(event, false)
	_ = data.Writeln(line)
}

// stackTreeRefreshEveryNPolls controls how often followLogs re-walks the
// nested-stack tree to discover stacks that weren't there yet at the initial
// walk (e.g. one created after --follow started, or one whose
// PhysicalResourceId only became available once its own creation completed).
// Refreshing on every single event poll would multiply ListStackResources
// calls across the whole tree by the same cadence as event polling; new
// nested stacks appear far less often than new events, so a slower, separate
// cadence keeps the refresh's API cost low without giving up discovery. A
// var (not const) so tests can shrink the cadence instead of driving
// followLogs through eventPollInterval-length real sleeps.
var stackTreeRefreshEveryNPolls = 10

// followLogs tails new events across every stack in names (initially a
// nested-stack tree flattened once by runLogs) until ctx is canceled,
// periodically re-walking rootStackName's tree (see
// stackTreeRefreshEveryNPolls) to pick up stacks discovered after the initial
// walk. Unlike watch, it does not stop at a terminal stack status: --follow is
// tail -f style, ended by the caller (Ctrl+C), matching this repo's existing
// --follow convention (cmd/container, cmd/devcontainer, cmd/composition).
func followLogs(ctx context.Context, client CloudFormationClient, rootStackName string, names []string, summary map[string]any) (map[string]any, error) {
	seen := make(map[string]map[string]bool, len(names))
	for _, name := range names {
		seen[name] = make(map[string]bool)
	}

	eventCount := 0
	pollCount := 0
	for {
		var batch []cfntypes.StackEvent
		for _, name := range names {
			events, _, err := pollStackEvents(ctx, client, name, seen[name], OperationLogs)
			if err != nil {
				return summary, err
			}
			batch = append(batch, events...)
		}
		sort.Slice(batch, func(i, j int) bool {
			return timeValue(batch[i].Timestamp).Before(timeValue(batch[j].Timestamp))
		})
		for i := range batch {
			writeLogLine(&batch[i])
			eventCount++
		}
		summary["event_count"] = eventCount

		pollCount++
		if pollCount%stackTreeRefreshEveryNPolls == 0 {
			// A refresh failure (e.g. transient throttling) must not abort an
			// otherwise-healthy follow session — already-tracked stacks keep
			// being polled either way; only growing the tracked set is
			// deferred to the next refresh window.
			if refreshed, err := refreshFollowedStacks(ctx, client, rootStackName, names, seen); err == nil {
				names = refreshed
			}
		}

		select {
		case <-ctx.Done():
			return summary, nil
		case <-time.After(eventPollInterval):
		}
	}
}

// refreshFollowedStacks re-walks rootStackName's nested-stack tree and
// returns names with any newly discovered stacks appended, initializing a
// fresh, empty seen map entry for each new stack in place. Every
// already-tracked stack's existing seen map is left untouched, so events
// already emitted are never re-emitted after a refresh.
func refreshFollowedStacks(ctx context.Context, client CloudFormationClient, rootStackName string, names []string, seen map[string]map[string]bool) ([]string, error) {
	root, err := buildStackTree(ctx, client, rootStackName)
	if err != nil {
		return names, err
	}
	for _, name := range flattenStackNames(root) {
		if _, tracked := seen[name]; tracked {
			continue
		}
		seen[name] = make(map[string]bool)
		names = append(names, name)
	}
	return names, nil
}

// renderEventChart groups events by stack and logical resource ID and prints each
// resource's status transitions on one line — a compact per-resource timeline
// rather than a flat chronological event stream. When the events span more than
// one stack (nested stacks), rows are labeled with the stack name and logical ID;
// a single stack's rows carry the logical ID alone. A stack ARN appears only when
// two different stacks share a name (for example a deleted and re-created stack),
// where the name alone would merge their rows.
func renderEventChart(events []cfntypes.StackEvent) {
	type resourceKey struct {
		stackID   string
		logicalID string
	}
	order := []resourceKey{}
	byResource := map[resourceKey][]string{}
	stackIDsByName := map[string]map[string]bool{}
	for i := range events {
		e := &events[i]
		key := resourceKey{stackID: stringValue(e.StackId), logicalID: stringValue(e.LogicalResourceId)}
		if _, seen := byResource[key]; !seen {
			order = append(order, key)
		}
		byResource[key] = append(byResource[key], string(e.ResourceStatus))
		name := chartStackName(e)
		if stackIDsByName[name] == nil {
			stackIDsByName[name] = map[string]bool{}
		}
		stackIDsByName[name][key.stackID] = true
	}
	names := map[string]string{}
	for i := range events {
		names[stringValue(events[i].StackId)] = chartStackName(&events[i])
	}
	multipleStacks := len(names) > 1
	for _, key := range order {
		label := key.logicalID
		if multipleStacks && key.stackID != "" {
			stack := names[key.stackID]
			if len(stackIDsByName[stack]) > 1 {
				stack = key.stackID
			}
			label = stack + "/" + label
		}
		_ = data.Writeln(fmt.Sprintf("%-30s %s", label, strings.Join(byResource[key], " -> ")))
	}
}

// chartStackName is the display name of an event's stack: the event's StackName, falling back to
// the name parsed from its StackId.
func chartStackName(event *cfntypes.StackEvent) string {
	if name := stringValue(event.StackName); name != "" {
		return name
	}
	return stackNameFromID(stringValue(event.StackId))
}

// runWatch attaches to a stack's in-progress (or already-terminal) operation
// and streams events until it reaches a terminal status — the same polling
// loop apply/delete use internally, exposed as its own verb for attaching to
// an operation already in progress, including one started outside Atmos.
func runWatch(ctx context.Context, client CloudFormationClient, stackName string, summary map[string]any) (map[string]any, error) {
	// Watching attaches to an existing operation, so its existing history is
	// intentionally fresh relative to an empty, valid baseline. This allows an
	// already-terminal operation to finish without waiting for new events.
	status, err := streamStackEvents(ctx, client, stackName, eventBaseline{valid: true}, OperationWatch)
	if err != nil {
		return summary, err
	}
	summary["final_status"] = string(status)
	if isFailedStackStatus(status) {
		return summary, fmt.Errorf("%w: stack %s ended in status %s", errUtils.ErrAwsCloudFormationOperationFailed, stackName, status)
	}
	return summary, nil
}
