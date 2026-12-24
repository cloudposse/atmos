// Package generate provides functionality to generate files from the generate section
// in Atmos stack configuration.
package generate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"

	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
	"go.yaml.in/yaml/v3"

	errUtils "github.com/cloudposse/atmos/errors"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/ui"
	"github.com/cloudposse/atmos/pkg/yaml/scalar"
)

// filePermissions is the default permission mode for generated config files.
const filePermissions = 0o644

// File extension constants for serialization format detection.
const (
	ExtJSON   = ".json"
	ExtYAML   = ".yaml"
	ExtYML    = ".yml"
	ExtTF     = ".tf"
	ExtHCL    = ".hcl"
	ExtTFVars = ".tfvars"
)

// labeledBlockTypes defines Terraform block types that require labels.
// The value indicates the number of labels required.
var labeledBlockTypes = map[string]int{
	"variable": 1, // variable "name" {}.
	"output":   1, // output "name" {}.
	"provider": 1, // provider "aws" {}.
	"module":   1, // module "name" {}.
	"resource": 2, // resource "type" "name" {}.
	"data":     2, // data "type" "name" {}.
}

// GenerateConfig contains configuration for file generation.
type GenerateConfig struct {
	// DryRun when true, shows what would be generated without writing.
	DryRun bool
	// Clean when true, deletes generated files instead of creating.
	Clean bool
}

// GenerateResult contains information about a generated file.
type GenerateResult struct {
	// Filename is the name of the generated file.
	Filename string
	// Path is the full path where the file was written.
	Path string
	// Created indicates if the file was created (vs updated).
	Created bool
	// Deleted indicates if the file was deleted (clean mode).
	Deleted bool
	// Skipped indicates if the file was skipped (dry-run mode).
	Skipped bool
	// Error contains any error that occurred.
	Error error
}

// GenerateFiles generates files from the generate section of a component configuration.
// It returns a slice of GenerateResult describing what was generated.
func GenerateFiles(
	generateSection map[string]any,
	componentDir string,
	templateContext map[string]any,
	config GenerateConfig,
) ([]GenerateResult, error) {
	defer perf.Track(nil, "generate.GenerateFiles")()

	if generateSection == nil {
		return nil, nil
	}

	var results []GenerateResult

	for filename, content := range generateSection {
		result := GenerateResult{Filename: filename}
		filePath := filepath.Join(componentDir, filename)
		result.Path = filePath

		if config.Clean {
			processCleanFile(&result, filePath, config.DryRun)
		} else {
			processGenerateFile(&result, fileContext{
				filename:        filename,
				filePath:        filePath,
				content:         content,
				templateContext: templateContext,
				dryRun:          config.DryRun,
			})
		}

		results = append(results, result)
	}

	// Emit summary (skip for dry-run which shows individual files).
	if !config.DryRun {
		emitSummary(results, config.Clean, componentDir)
	}

	return results, nil
}

// emitSummary outputs the results of file generation/clean operation.
// Shows individual files that changed, plus a summary line.
func emitSummary(results []GenerateResult, isClean bool, componentDir string) { //nolint:revive,cyclop
	var createdFiles, updatedFiles, deletedFiles []string
	var fileErrors []error
	var unchanged, errors int

	for _, r := range results {
		if r.Error != nil { //nolint:nestif,gocritic
			errors++
			fileErrors = append(fileErrors, r.Error)
		} else if r.Deleted {
			deletedFiles = append(deletedFiles, r.Filename)
		} else if r.Skipped {
			unchanged++
		} else if r.Created {
			createdFiles = append(createdFiles, r.Filename)
		} else {
			updatedFiles = append(updatedFiles, r.Filename)
		}
	}

	// No output if nothing changed (all unchanged or skipped).
	if len(createdFiles) == 0 && len(updatedFiles) == 0 && len(deletedFiles) == 0 && errors == 0 {
		return
	}

	relDir := relativePath(componentDir)

	// Show individual files that changed.
	for _, f := range createdFiles {
		ui.Successf("Created `%s`", filepath.Join(relDir, f))
	}
	for _, f := range updatedFiles {
		ui.Successf("Updated `%s`", filepath.Join(relDir, f))
	}
	for _, f := range deletedFiles {
		ui.Successf("Deleted `%s`", filepath.Join(relDir, f))
	}
	// Show each file-generation error's actual message. The summary line below only
	// ever reported a bare count ("1 errors") with the underlying cause discarded —
	// silently dropping exactly the detail needed to tell a real render/write failure
	// apart from, say, a stale YAML-function value.
	for _, err := range fileErrors {
		ui.Errorf("%s", err)
	}

	// Build summary parts, omitting any zero counts.
	var parts []string
	if len(createdFiles) > 0 {
		parts = append(parts, fmt.Sprintf("%d created", len(createdFiles)))
	}
	if len(updatedFiles) > 0 {
		parts = append(parts, fmt.Sprintf("%d updated", len(updatedFiles)))
	}
	if unchanged > 0 {
		parts = append(parts, fmt.Sprintf("%d unchanged", unchanged))
	}
	if len(deletedFiles) > 0 {
		parts = append(parts, fmt.Sprintf("%d deleted", len(deletedFiles)))
	}
	if errors > 0 {
		parts = append(parts, fmt.Sprintf("%d errors", errors))
	}

	// Show summary line. A real generation error must not read as a success, even
	// when other files in the same component generated cleanly.
	summary := strings.Join(parts, ", ")
	verb, hasErrors := summaryVerb(isClean, errors)
	if hasErrors {
		ui.Errorf("%s `%s` (%s)", verb, relDir, summary)
	} else {
		ui.Successf("%s `%s` (%s)", verb, relDir, summary)
	}
}

// summaryVerb picks emitSummary's headline verb ("Generated"/"Cleaned") and reports
// whether the summary line must use error styling (errors > 0), independent of isClean.
func summaryVerb(isClean bool, errors int) (verb string, hasErrors bool) {
	verb = "Generated"
	if isClean {
		verb = "Cleaned"
	}
	return verb, errors > 0
}

// fileContext holds context for file generation operations.
type fileContext struct {
	filename        string
	filePath        string
	content         any
	templateContext map[string]any
	dryRun          bool
}

// relativePath returns a relative path from the current working directory.
// Falls back to the absolute path if relative path computation fails.
func relativePath(absPath string) string {
	cwd, err := os.Getwd()
	if err != nil {
		return absPath
	}
	relPath, err := filepath.Rel(cwd, absPath)
	if err != nil {
		return absPath
	}
	return relPath
}

// processCleanFile handles file deletion in clean mode.
func processCleanFile(result *GenerateResult, filePath string, dryRun bool) {
	if dryRun {
		result.Skipped = true
		ui.Infof("Would delete `%s`", relativePath(filePath))
		return
	}

	if err := os.Remove(filePath); err != nil {
		if os.IsNotExist(err) {
			result.Skipped = true
		} else {
			result.Error = fmt.Errorf("failed to delete %s: %w", filePath, err)
		}
		return
	}

	result.Deleted = true
}

// processGenerateFile handles file generation in generate mode.
func processGenerateFile(result *GenerateResult, ctx fileContext) {
	fileContent, err := renderContent(ctx.filename, ctx.content, ctx.templateContext)
	if err != nil {
		result.Error = fmt.Errorf("failed to render %s: %w", ctx.filename, err)
		return
	}

	if ctx.dryRun {
		result.Skipped = true
		ui.Infof("Would generate `%s`", relativePath(ctx.filePath))
		return
	}

	// Check if file exists and compare content.
	existingContent, readErr := os.ReadFile(ctx.filePath)
	if readErr == nil { //nolint:gocritic
		// File exists - check if content changed.
		if bytes.Equal(existingContent, fileContent) {
			// Content unchanged - skip silently.
			result.Skipped = true
			return
		}
		// Content changed - will update.
		result.Created = false
	} else if os.IsNotExist(readErr) {
		// File doesn't exist - will create.
		result.Created = true
	} else {
		// Other read error.
		result.Error = fmt.Errorf("%w: failed to read existing %s: %w", errUtils.ErrFileOperation, ctx.filePath, readErr)
		return
	}

	// Write file with standard permissions for config files.
	if err := os.WriteFile(ctx.filePath, fileContent, filePermissions); err != nil {
		result.Error = fmt.Errorf("%w: failed to write %s: %w", errUtils.ErrFileOperation, ctx.filePath, err)
		return
	}
}

// GetGenerateFilenames extracts the list of filenames from a generate section.
// This is used by terraform clean to know which files to delete.
func GetGenerateFilenames(generateSection map[string]any) []string {
	defer perf.Track(nil, "generate.GetGenerateFilenames")()

	if generateSection == nil {
		return nil
	}

	filenames := make([]string, 0, len(generateSection))
	for filename := range generateSection {
		filenames = append(filenames, filename)
	}
	return filenames
}

// RenderContent renders one generation entry without changing its destination.
func RenderContent(filename string, content any, templateContext map[string]any) ([]byte, error) {
	defer perf.Track(nil, "generate.RenderContent")()
	return renderContent(filename, content, templateContext)
}

// renderContent renders the content for a file based on its type and extension.
func renderContent(filename string, content any, templateContext map[string]any) ([]byte, error) {
	switch v := content.(type) {
	case string:
		// String content is a Go template.
		return renderTemplate(filename, v, templateContext)
	case map[string]any:
		// Map content is serialized based on file extension.
		return serializeByExtension(filename, v, templateContext)
	default:
		return nil, fmt.Errorf("%w: unsupported content type %T for file %s", errUtils.ErrInvalidConfig, content, filename)
	}
}

// renderTemplate renders a Go template string with the given context.
func renderTemplate(name, templateStr string, context map[string]any) ([]byte, error) {
	tmpl, err := template.New(name).Parse(templateStr)
	if err != nil {
		return nil, fmt.Errorf("template parse error: %w", err)
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, context); err != nil {
		return nil, fmt.Errorf("template execution error: %w", err)
	}

	return buf.Bytes(), nil
}

// yamlIndent is the number of spaces to use for YAML indentation.
const yamlIndent = 2

// serializeByExtension serializes a map to the appropriate format based on file extension.
// All formats are pretty-printed with proper indentation for readability.
func serializeByExtension(filename string, content map[string]any, templateContext map[string]any) ([]byte, error) {
	ext := strings.ToLower(filepath.Ext(filename))

	// First, render any template strings in the content.
	rendered, err := renderMapTemplates(content, templateContext)
	if err != nil {
		return nil, err
	}

	switch ext {
	case ExtJSON:
		return json.MarshalIndent(rendered, "", "  ")
	case ExtYAML, ExtYML:
		return serializeToYAML(rendered)
	case ExtHCL, ExtTF:
		return serializeToHCL(rendered)
	case ExtTFVars:
		return serializeToTFVars(rendered)
	default:
		// Default to JSON for unknown extensions.
		return json.MarshalIndent(rendered, "", "  ")
	}
}

// serializeToYAML converts a map to pretty-printed YAML format.
func serializeToYAML(content map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(yamlIndent)

	if err := encoder.Encode(content); err != nil {
		return nil, fmt.Errorf("YAML encoding error: %w", err)
	}

	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("YAML encoder close error: %w", err)
	}

	return buf.Bytes(), nil
}

// renderMapTemplates recursively renders template strings in a map.
func renderMapTemplates(content map[string]any, templateContext map[string]any) (map[string]any, error) {
	result := make(map[string]any)

	for key, value := range content {
		switch v := value.(type) {
		case string:
			// Render template string.
			rendered, err := renderTemplate(key, v, templateContext)
			if err != nil {
				return nil, fmt.Errorf("error rendering template for key %s: %w", key, err)
			}
			result[key] = string(rendered)
		case map[string]any:
			// Recursively render nested maps.
			rendered, err := renderMapTemplates(v, templateContext)
			if err != nil {
				return nil, err
			}
			result[key] = rendered
		case []any:
			// Handle arrays.
			rendered, err := renderArrayTemplates(v, templateContext)
			if err != nil {
				return nil, err
			}
			result[key] = rendered
		default:
			// Keep other types as-is.
			result[key] = value
		}
	}

	return result, nil
}

// renderArrayTemplates recursively renders template strings in an array.
func renderArrayTemplates(content []any, templateContext map[string]any) ([]any, error) {
	result := make([]any, len(content))

	for i, value := range content {
		switch v := value.(type) {
		case string:
			rendered, err := renderTemplate(fmt.Sprintf("[%d]", i), v, templateContext)
			if err != nil {
				return nil, err
			}
			result[i] = string(rendered)
		case map[string]any:
			rendered, err := renderMapTemplates(v, templateContext)
			if err != nil {
				return nil, err
			}
			result[i] = rendered
		case []any:
			rendered, err := renderArrayTemplates(v, templateContext)
			if err != nil {
				return nil, err
			}
			result[i] = rendered
		default:
			result[i] = value
		}
	}

	return result, nil
}

// serializeToHCL converts a map to HCL format.
func serializeToHCL(content map[string]any) ([]byte, error) {
	f := hclwrite.NewEmptyFile()
	body := f.Body()

	if err := writeHCLBlock(body, content); err != nil {
		return nil, err
	}

	return f.Bytes(), nil
}

// sortedKeys returns the keys of a map in sorted order.
// This ensures deterministic output for HCL serialization.
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// serializeToTFVars converts a map to .tfvars format.
// Unlike .tf files, .tfvars only contains flat attribute assignments (no blocks).
// Nested maps are written as HCL object syntax: { key = value }.
func serializeToTFVars(content map[string]any) ([]byte, error) {
	f := hclwrite.NewEmptyFile()
	body := f.Body()

	// Iterate in sorted order for deterministic output.
	for _, key := range sortedKeys(content) {
		value := content[key]
		ctyVal, err := toCtyValue(value)
		if err != nil {
			return nil, fmt.Errorf("%w: error converting %s to tfvars: %w", errUtils.ErrInvalidConfig, key, err)
		}
		body.SetAttributeValue(key, ctyVal)
	}

	return f.Bytes(), nil
}

// knownBlockTypes lists HCL block types that should be rendered as blocks at the top level.
// Maps with these keys become unlabeled blocks (e.g., locals {}, terraform {}).
var knownBlockTypes = map[string]bool{
	"locals":    true,
	"terraform": true,
}

// writeHCLBlock writes content to an HCL body at the top level.
// Handles both labeled blocks (variable, output, resource, data, etc.) and
// unlabeled blocks (locals, terraform). Maps inside blocks are rendered as attributes.
func writeHCLBlock(body *hclwrite.Body, content map[string]any) error {
	// Iterate in sorted order for deterministic output.
	for _, key := range sortedKeys(content) {
		value := content[key]
		mapValue, isMap := value.(map[string]any)
		if !isMap {
			// Non-map values are always attributes.
			ctyVal, err := toCtyValue(value)
			if err != nil {
				return fmt.Errorf("%w: error converting %s to HCL: %w", errUtils.ErrInvalidConfig, key, err)
			}
			body.SetAttributeValue(key, ctyVal)
			continue
		}

		// Handle map values based on block type.
		labelCount, isLabeled := labeledBlockTypes[key]
		switch {
		case isLabeled:
			// Write labeled blocks (e.g., variable "name" {}, resource "type" "name" {}).
			if err := writeLabeledBlocks(body, key, mapValue, labelCount); err != nil {
				return err
			}
		case knownBlockTypes[key]:
			// Create an unlabeled block for known block types (e.g., locals {}, terraform {}).
			// Inside these blocks, nested maps become attributes, not blocks.
			block := body.AppendNewBlock(key, nil)
			if err := writeBlockBody(block.Body(), mapValue); err != nil {
				return err
			}
		default:
			// Unknown map at top level - treat as attribute value.
			ctyVal, err := toCtyValue(mapValue)
			if err != nil {
				return fmt.Errorf("%w: error converting %s to HCL: %w", errUtils.ErrInvalidConfig, key, err)
			}
			body.SetAttributeValue(key, ctyVal)
		}
	}
	return nil
}

// writeLabeledBlocks writes HCL blocks that require labels.
// For single-label types (variable, output, module, provider).
//
//	Input: {"app_name": {"type": "string"}}.
//	Output: variable "app_name" { type = "string" }.
//
// For double-label types (resource, data).
//
//	Input: {"aws_instance": {"my_instance": {"ami": "ami-123"}}}.
//	Output: resource "aws_instance" "my_instance" { ami = "ami-123" }.
func writeLabeledBlocks(body *hclwrite.Body, blockType string, content map[string]any, labelCount int) error {
	// Iterate in sorted order for deterministic output.
	for _, firstLabel := range sortedKeys(content) {
		firstValue := content[firstLabel]
		firstMap, ok := firstValue.(map[string]any)
		if !ok {
			return fmt.Errorf("%w: labeled block %s %q expects a map, got %T", errUtils.ErrInvalidConfig, blockType, firstLabel, firstValue)
		}

		switch labelCount {
		case 1:
			// Single label: variable "name" {}, output "name" {}, etc.
			block := body.AppendNewBlock(blockType, []string{firstLabel})
			if err := writeBlockBody(block.Body(), firstMap); err != nil {
				return err
			}
		case 2:
			// Double label: resource "type" "name" {}, data "type" "name" {}.
			// Iterate in sorted order for deterministic output.
			for _, secondLabel := range sortedKeys(firstMap) {
				secondValue := firstMap[secondLabel]
				secondMap, ok := secondValue.(map[string]any)
				if !ok {
					return fmt.Errorf("%w: labeled block %s %q %q expects a map, got %T", errUtils.ErrInvalidConfig, blockType, firstLabel, secondLabel, secondValue)
				}
				block := body.AppendNewBlock(blockType, []string{firstLabel, secondLabel})
				if err := writeBlockBody(block.Body(), secondMap); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// writeBlockBody writes the body content of an HCL block.
// All values including maps are written as attributes using toCtyValue.
// This ensures maps like tags = { Name = "value" } render correctly with "=".
func writeBlockBody(body *hclwrite.Body, content map[string]any) error {
	// Iterate in sorted order for deterministic output.
	for _, key := range sortedKeys(content) {
		value := content[key]
		// Convert all values to cty and set as attributes.
		// Maps will be rendered as object values: key = { ... }.
		ctyVal, err := toCtyValue(value)
		if err != nil {
			return fmt.Errorf("%w: error converting %s to HCL: %w", errUtils.ErrInvalidConfig, key, err)
		}
		body.SetAttributeValue(key, ctyVal)
	}
	return nil
}

// toCtyValue converts a Go value to a cty.Value for HCL serialization.
// Uses TupleVal for slices and ObjectVal for maps to support mixed types.
func toCtyValue(value any) (cty.Value, error) {
	switch v := value.(type) {
	case string:
		return cty.StringVal(v), nil
	case bool:
		return cty.BoolVal(v), nil
	case int:
		return cty.NumberIntVal(int64(v)), nil
	case int64:
		return cty.NumberIntVal(v), nil
	case uint64:
		return cty.NumberUIntVal(v), nil
	case scalar.Number:
		return preservedCtyNumber(v)
	case float64:
		return cty.NumberFloatVal(v), nil
	case []any:
		return sliceToCtyTuple(v)
	case map[string]any:
		return mapToCtyObject(v)
	case nil:
		return cty.NullVal(cty.DynamicPseudoType), nil
	default:
		return cty.NilVal, errUtils.ErrUnsupportedInputType
	}
}

// sliceToCtyTuple converts a Go slice to a cty.TupleVal.
// Using TupleVal instead of ListVal allows mixed element types.
func sliceToCtyTuple(v []any) (cty.Value, error) {
	if len(v) == 0 {
		return cty.EmptyTupleVal, nil
	}
	vals := make([]cty.Value, len(v))
	for i, item := range v {
		val, err := toCtyValue(item)
		if err != nil {
			return cty.NilVal, err
		}
		vals[i] = val
	}
	return cty.TupleVal(vals), nil
}

// mapToCtyObject converts a Go map to a cty.ObjectVal.
// Using ObjectVal instead of MapVal allows mixed value types.
func mapToCtyObject(v map[string]any) (cty.Value, error) {
	if len(v) == 0 {
		return cty.EmptyObjectVal, nil
	}
	vals := make(map[string]cty.Value)
	for key, item := range v {
		val, err := toCtyValue(item)
		if err != nil {
			return cty.NilVal, err
		}
		vals[key] = val
	}
	return cty.ObjectVal(vals), nil
}

// hclwrite expands numbers in fixed-point notation. Limit the binary exponent
// before rendering so even a 512-bit cty mantissa fits in about 5 KiB of text.
const maxHCLBinaryExponent = 1 << 14

func preservedCtyNumber(n scalar.Number) (cty.Value, error) {
	if _, err := n.MarshalJSON(); err != nil {
		return cty.NilVal, fmt.Errorf("%w: %w", errUtils.ErrInvalidConfig, err)
	}
	value, err := cty.ParseNumberVal(string(n))
	if err != nil {
		return cty.NilVal, fmt.Errorf("%w: %w", errUtils.ErrInvalidConfig, err)
	}
	number := value.AsBigFloat()
	exponent := number.MantExp(nil)
	if number.IsInf() || exponent > maxHCLBinaryExponent || exponent < -maxHCLBinaryExponent {
		return cty.NilVal, fmt.Errorf("%w: number exceeds the HCL range", errUtils.ErrInvalidConfig)
	}
	return value, nil
}
