package markdown

import (
	"crdx.org/col"

	"github.com/yuin/goldmark/extension/ast"

	"crdx.org/oh/pkg/ui/style"
)

func isTable(node any) bool {
	_, is := node.(*ast.Table)
	return is
}

func (self *renderer) renderExtensionBlock(node any) bool {
	table, is := node.(*ast.Table)
	if !is {
		return false
	}

	self.add(self.renderTable(table)...)
	return true
}

func (self *renderer) renderExtensionInline(node any) (string, bool) {
	switch node := node.(type) {
	case *ast.Strikethrough:
		return over(col.Strikethrough, self.renderInline(node)), true

	case *ast.TaskCheckBox:
		if node.IsChecked {
			return style.Success("[x] "), true
		}

		return style.Subtle("[ ] "), true
	}

	return "", false
}
