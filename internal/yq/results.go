package yq

import (
	"bytes"
	"container/list"
	"io"
	"strings"

	"github.com/mikefarah/yq/v4/pkg/yqlib"

	"github.com/cloudposse/atmos/pkg/perf"
)

// sequenceTag is the YAML tag of a sequence node.
const sequenceTag = "!!seq"

// resultCollector is a yqlib.Printer that keeps every result node instead of printing it,
// so the caller can decide how several results are rendered.
type resultCollector struct {
	nodes []*yqlib.CandidateNode
}

func (c *resultCollector) PrintResults(matchingNodes *list.List) error {
	defer perf.Track(nil, "yq.resultCollector.PrintResults")()

	for el := matchingNodes.Front(); el != nil; el = el.Next() {
		if node, ok := el.Value.(*yqlib.CandidateNode); ok {
			c.nodes = append(c.nodes, node)
		}
	}
	return nil
}

func (c *resultCollector) PrintedAnything() bool {
	defer perf.Track(nil, "yq.resultCollector.PrintedAnything")()

	return len(c.nodes) > 0
}

func (c *resultCollector) SetAppendix(io.Reader) {
	defer perf.Track(nil, "yq.resultCollector.SetAppendix")()
}

func (c *resultCollector) SetNulSepOutput(bool) {
	defer perf.Track(nil, "yq.resultCollector.SetNulSepOutput")()
}

// evaluateResults runs the parsed expression over every document of yamlText and prints the
// results with encoder. A single result is printed as is. Several results (for example from
// `.[].name` or the comma operator) are printed as one YAML sequence holding them in order:
// printed one after another, plain scalars would otherwise read back as a single folded
// string ("a b"), and results from several documents as only the first document.
func evaluateResults(expression *yqlib.ExpressionNode, yamlText string, encoder yqlib.Encoder, decoder yqlib.Decoder) (string, error) {
	collector := &resultCollector{}
	if _, err := yqlib.NewStreamEvaluator().Evaluate("", strings.NewReader(yamlText), expression, collector, decoder); err != nil {
		return "", err
	}

	results := list.New()
	switch len(collector.nodes) {
	case 0:
		return "", nil
	case 1:
		results.PushBack(collector.nodes[0])
	default:
		sequence := &yqlib.CandidateNode{Kind: yqlib.SequenceNode, Tag: sequenceTag}
		for _, node := range collector.nodes {
			sequence.AddChild(node)
		}
		results.PushBack(sequence)
	}

	out := new(bytes.Buffer)
	if err := yqlib.NewPrinter(encoder, yqlib.NewSinglePrinterWriter(out)).PrintResults(results); err != nil {
		return "", err
	}
	return out.String(), nil
}
