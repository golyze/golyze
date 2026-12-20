package taint

import (
	"errors"
	"reflect"

	"github.com/securego/gosec/v2/analyzers"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/buildssa"
	"golang.org/x/tools/go/callgraph"
)

// sharedCache is the part of gosec's per-package analysis cache the
// analyzers use.
type sharedCache interface {
	CallGraph() *callgraph.Graph
}

// ssaResultOf returns the SSA and the shared cache of gosec's SSA result,
// whose type is internal to gosec: a pointer to a struct with the fields
// SSA and Shared.
func ssaResultOf(pass *analysis.Pass) (*buildssa.SSA, sharedCache, error) {
	r, ok := pass.ResultOf[buildssa.Analyzer]
	if !ok {
		return nil, nil, errors.New("no SSA result found in analysis pass")
	}
	v := reflect.ValueOf(r)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return nil, nil, errors.New("invalid SSA result type")
	}
	ssaField, sharedField := v.Elem().FieldByName("SSA"), v.Elem().FieldByName("Shared")
	if !ssaField.IsValid() || !sharedField.IsValid() {
		return nil, nil, errors.New("invalid SSA result type")
	}
	ssaResult, ok := ssaField.Interface().(*buildssa.SSA)
	if !ok || ssaResult == nil {
		return nil, nil, errors.New("invalid SSA result type")
	}
	var shared sharedCache
	if sharedField.Kind() == reflect.Pointer && !sharedField.IsNil() {
		if shared, ok = sharedField.Interface().(sharedCache); !ok {
			return nil, nil, errors.New("invalid SSA result type")
		}
	}
	return ssaResult, shared, nil
}

// Analyzers returns, by gosec's rule ID, the builders of gosec's taint
// analyzers on the copy, as gosec's analyzers package builds them on its own.
func Analyzers() map[string]func(id, description string) *analysis.Analyzer {
	build := func(rule RuleInfo, config func() Config) func(string, string) *analysis.Analyzer {
		return func(id, description string) *analysis.Analyzer {
			c := config()
			r := rule
			r.ID = id
			r.Description = description
			return NewGosecAnalyzer(&r, &c)
		}
	}
	return map[string]func(string, string) *analysis.Analyzer{
		"G120": build(analyzers.FormParsingLimitRule, analyzers.FormParsingLimits),
		"G701": build(analyzers.SQLInjectionRule, analyzers.SQLInjection),
		"G702": build(analyzers.CommandInjectionRule, analyzers.CommandInjection),
		"G703": build(analyzers.PathTraversalRule, analyzers.PathTraversal),
		"G704": build(analyzers.SSRFRule, analyzers.SSRF),
		"G705": build(analyzers.XSSRule, analyzers.XSS),
		"G706": build(analyzers.LogInjectionRule, analyzers.LogInjection),
		"G707": build(analyzers.SMTPInjectionRule, analyzers.SMTPInjection),
		"G708": build(analyzers.SSTIRule, analyzers.SSTI),
		"G709": build(analyzers.UnsafeDeserializationRule, analyzers.UnsafeDeserialization),
		"G710": build(analyzers.OpenRedirectRule, analyzers.OpenRedirect),
	}
}
