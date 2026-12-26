package bashlayout

import (
	"bytes"
	"slices"
	"strings"
	"unicode/utf8"

	"crdx.org/oh/pkg/strutil"
	"mvdan.cc/sh/v3/syntax"
)

func LayOutLine(command string) string {
	parsedScript, err := parse(command)
	switch {
	case err != nil:
		return joinLines(command)
	case hasHereDocument(parsedScript):
		return strutil.GetFirstLine(command)
	default:
		return format(parsedScript)
	}
}

func hasHereDocument(parsedScript *syntax.File) bool {
	isFound := false

	syntax.Walk(parsedScript, func(node syntax.Node) bool {
		if redirect, ok := node.(*syntax.Redirect); ok && redirect.Hdoc != nil {
			isFound = true
		}

		return !isFound
	})

	return isFound
}

const layoutIndent = 2

var lineBreaks = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func LayOutLines(command string, columns int) []string {
	command = strings.TrimSpace(lineBreaks.Replace(command))
	if command == "" {
		return nil
	}

	parser := syntax.NewParser(syntax.Variant(syntax.LangBash), syntax.KeepComments(true))
	parsedScript, err := parser.Parse(strings.NewReader(command), "")
	if err != nil {
		return strings.Split(command, "\n")
	}

	if splitCommand := insertBreaks(command, append(findChainBreaks(command, parsedScript), findPipeBreaks(command, parsedScript, columns)...)); splitCommand != command {
		if splitScript, err := parser.Parse(strings.NewReader(splitCommand), ""); err == nil && haveSameMeaning(command, splitCommand) {
			parsedScript = splitScript
		}
	}

	var output bytes.Buffer
	err = syntax.NewPrinter(syntax.Indent(layoutIndent), syntax.SpaceRedirects(true)).Print(&output, parsedScript)
	layout := alignPipeStages(parser, strings.TrimRight(output.String(), "\n"))
	if err != nil || !haveSameMeaning(command, layout) {
		return strings.Split(command, "\n")
	}

	return strings.Split(layout, "\n")
}

func findChainBreaks(command string, parsedScript *syntax.File) []int {
	var breaks []int
	for _, statement := range parsedScript.Stmts {
		breaks = append(breaks, findOperatorBreaks(command, statement, isChain)...)
	}
	return breaks
}

func findPipeBreaks(command string, parsedScript *syntax.File, columns int) []int {
	if columns <= 0 {
		return nil
	}

	var breaks []int
	for _, pipeline := range listChainLinks(parsedScript) {
		if utf8.RuneCountInString(printScript(pipeline, syntax.SingleLine(true)))+layoutIndent > columns {
			breaks = append(breaks, findOperatorBreaks(command, pipeline, isPipe)...)
		}
	}
	return breaks
}

func listChainLinks(parsedScript *syntax.File) []*syntax.Stmt {
	var links []*syntax.Stmt

	var walk func(statement *syntax.Stmt)
	walk = func(statement *syntax.Stmt) {
		if binary, isBinary := statement.Cmd.(*syntax.BinaryCmd); isBinary && isChain(binary.Op) {
			walk(binary.X)
			walk(binary.Y)
			return
		}
		links = append(links, statement)
	}
	for _, statement := range parsedScript.Stmts {
		walk(statement)
	}
	return links
}

func findOperatorBreaks(command string, statement *syntax.Stmt, isWanted func(syntax.BinCmdOperator) bool) []int {
	binary, isBinary := statement.Cmd.(*syntax.BinaryCmd)
	if !isBinary || !isWanted(binary.Op) {
		return nil
	}

	breaks := findOperatorBreaks(command, binary.X, isWanted)
	if after := int(binary.OpPos.Offset()) + len(binary.Op.String()); !strings.HasPrefix(strings.TrimLeft(command[after:], " \t"), "\n") {
		breaks = append(breaks, after)
	}
	return append(breaks, findOperatorBreaks(command, binary.Y, isWanted)...)
}

func alignPipeStages(parser *syntax.Parser, layout string) string {
	parsedLayout, err := parser.Parse(strings.NewReader(layout), "")
	if err != nil {
		return layout
	}

	lines := strings.Split(layout, "\n")
	for _, link := range listChainLinks(parsedLayout) {
		stageIndent := int(link.Pos().Col()) - 1 + layoutIndent
		for _, stage := range listPipeStages(link)[1:] {
			if row := int(stage.Pos().Line()) - 1; int(stage.Pos().Col()) == len(lines[row])-len(strings.TrimLeft(lines[row], " \t"))+1 {
				lines[row] = strings.Repeat(" ", stageIndent) + strings.TrimLeft(lines[row], " \t")
			}
		}
	}
	return strings.Join(lines, "\n")
}

func listPipeStages(statement *syntax.Stmt) []*syntax.Stmt {
	binary, isBinary := statement.Cmd.(*syntax.BinaryCmd)
	if !isBinary || !isPipe(binary.Op) {
		return []*syntax.Stmt{statement}
	}
	return append(listPipeStages(binary.X), listPipeStages(binary.Y)...)
}

func isChain(operator syntax.BinCmdOperator) bool {
	return operator == syntax.AndStmt || operator == syntax.OrStmt
}

func isPipe(operator syntax.BinCmdOperator) bool {
	return operator == syntax.Pipe || operator == syntax.PipeAll
}

func insertBreaks(command string, breaks []int) string {
	slices.Sort(breaks)
	splitCommand := command
	for _, at := range slices.Backward(breaks) {
		splitCommand = splitCommand[:at] + "\n" + splitCommand[at:]
	}
	return splitCommand
}

func haveSameMeaning(first string, second string) bool {
	firstMeaning, firstErr := canonicalise(first)
	secondMeaning, secondErr := canonicalise(second)
	return firstErr == nil && secondErr == nil && firstMeaning == secondMeaning
}

func canonicalise(command string) (string, error) {
	parsedScript, err := parse(command)
	if err != nil {
		return "", err
	}

	var out bytes.Buffer
	if err := syntax.NewPrinter(syntax.SingleLine(true)).Print(&out, parsedScript); err != nil {
		return "", err
	}

	return out.String(), nil
}

func format(parsedScript *syntax.File) string {
	command := printScript(parsedScript, syntax.SingleLine(true))
	if _, err := parse(command); err == nil {
		return command
	}

	return joinLines(printScript(parsedScript))
}

func printScript(parsedScript syntax.Node, options ...syntax.PrinterOption) string {
	var output bytes.Buffer
	if err := syntax.NewPrinter(options...).Print(&output, parsedScript); err != nil {
		panic(err)
	}

	return strings.TrimSuffix(output.String(), "\n")
}

func joinLines(command string) string {
	var out strings.Builder
	isSeparated := true

	for line := range strings.FieldsFuncSeq(command, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			continue
		}

		if out.Len() > 0 {
			if isSeparated {
				out.WriteByte(' ')
			} else {
				out.WriteString("; ")
			}
		}

		out.WriteString(line)
		isSeparated = hasSeparator(line)
	}

	return out.String()
}

func hasSeparator(line string) bool {
	line = strings.TrimSpace(line)
	if line == "" {
		return true
	}

	if strings.ContainsRune(";&|<>", rune(line[len(line)-1])) || strings.HasSuffix(line, `\`) {
		return true
	}

	fields := strings.Fields(line)
	last := fields[len(fields)-1]

	return last == "then" || last == "do" || last == "else" || last == "in" || last == "{" || last == "("
}

func parse(command string) (*syntax.File, error) {
	return syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
}
