package main

import (
	"go/ast"

	"crdx.org/oh/internal/lint/runner"
)

const (
	approvalMessage = "ask through internal/app/approval, so every approval uses the same prompt"
	fitMessage      = "cut it with pkg/ui/fit, so everything drawn gives up its room by the same rules"
)

type owner struct {
	directory string
	message   string
}

var owners = map[string]owner{
	"menu.ChooseIndex":         {directory: "internal/app/onboarding/", message: approvalMessage},
	"tr.DenyOption":            {directory: "internal/app/approval/", message: approvalMessage},
	"tr.AllowOption":           {directory: "internal/app/approval/", message: approvalMessage},
	"tr.AllowOnceOption":       {directory: "internal/app/approval/", message: approvalMessage},
	"tr.AllowForMinutesOption": {directory: "internal/app/approval/", message: approvalMessage},
	"tr.AllowForSessionOption": {directory: "internal/app/approval/", message: approvalMessage},
	"width.Elide":              {directory: "pkg/ui/fit/", message: fitMessage},
	"width.ElideStart":         {directory: "pkg/ui/fit/", message: fitMessage},
}

func main() {
	runner.Main("owner", analyse)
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
		found, isOwned := owners[qualifier.Name+"."+selector.Sel.Name]
		if isOwned && !file.IsUnder(found.directory) {
			diagnostics = append(diagnostics, file.Report(selector, found.message))
		}
		return true
	})
	return diagnostics
}
