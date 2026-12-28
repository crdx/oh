package main

import (
	"go/ast"

	"crdx.org/oh/internal/lint/runner"
)

const message = "ask through internal/app/approval, so every approval uses the same prompt"

var promptOwners = map[string]string{
	"menu.ChooseIndex":         "internal/app/onboarding/",
	"tr.DenyOption":            "internal/app/approval/",
	"tr.AllowOption":           "internal/app/approval/",
	"tr.AllowOnceOption":       "internal/app/approval/",
	"tr.AllowForMinutesOption": "internal/app/approval/",
	"tr.AllowForSessionOption": "internal/app/approval/",
}

func main() {
	runner.Main("approvalprompt", analyse)
}

func analyse(file runner.File) []runner.Diagnostic {
	var diagnostics []runner.Diagnostic
	ast.Inspect(file.Syntax, func(node ast.Node) bool {
		selector, isSelector := node.(*ast.SelectorExpr)
		if !isSelector {
			return true
		}
		qualifier, isIdentifier := selector.X.(*ast.Ident)
		if !isIdentifier {
			return true
		}
		owner, isPrompt := promptOwners[qualifier.Name+"."+selector.Sel.Name]
		if isPrompt && !file.IsUnder(owner) {
			diagnostics = append(diagnostics, file.Report(selector, message))
		}
		return true
	})
	return diagnostics
}
