package linters

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), Analyzer, "a")
}

func TestPerfTrackRule(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), Analyzer, "perftrack")
}

func TestStarlarkStderrRule(t *testing.T) {
	plugin := &LintrollerPlugin{settings: Settings{StarlarkStderr: true}}
	analyzers, err := plugin.BuildAnalyzers()
	if err != nil {
		t.Fatal(err)
	}
	analysistest.Run(t, analysistest.TestData(), analyzers[0], starlarkPackage)
}
