package prompt

import (
	"path/filepath"
	"strings"

	"crdx.org/oh/internal/app/shell"
	"crdx.org/oh/internal/app/skill"
	"crdx.org/oh/pkg/agent"
)

type SubagentConfig struct {
	SessionName        string
	Name               string
	WorkspaceDir       string
	HomeDir            string
	ScratchDir         string
	ParentScratchDir   string
	ParentScratchHost  string
	SiblingScratchHost string
	IsParentUnconfined bool
	IsScratchReadable  bool
	HasShell           bool
	UserHome           string
	Paths              shell.Paths
	Skills             []skill.Skill
	DropsDirectory     string
	SharedPrompt       string
	ModelPrompt        string
	Notes              agent.NoteFormat
	Guidance           string
}

func FormatSubagentPrompt(config SubagentConfig) string {
	return mergeContexts(
		formatSubagentSection(config),
		formatSubagentScopeSection(config),
		formatSubagentNetworkSection(config),
		formatSubagentScratchSection(),
		formatSubagentHomeSection(),
		formatSubagentStateSection(config),
		skill.FormatContext(config.Skills),
		config.SharedPrompt,
		FormatGuidanceSection(config.Guidance),
		config.ModelPrompt,
		formatSubagentIdentitySection(config),
	)
}

func formatSubagentSection(config SubagentConfig) string {
	return formatSection("Subagent", []string{
		"- You are a subagent of session " + config.SessionName,
		"- Report your findings in your final answer",
		"- Your parent may send you messages while you work, and follow-ups after you answer",
		"- " + FormatNoteRule(config.Notes),
	})
}

func formatSubagentScopeSection(config SubagentConfig) string {
	lines := []string{formatPathToolRule(config.DropsDirectory != "", config.Paths)}
	lines = append(lines, formatDenyRules(config.Paths.Deny)...)
	lines = append(lines, formatConfiguredPathRules(config.Paths, config.ScratchDir, config.UserHome, config.HasShell)...)
	if config.HasShell {
		lines = append(lines, formatShellExecutionRules(skill.HasGlobal(config.Skills))...)
		lines = append(lines, shellRootRule)
	}
	lines = append(
		lines,
		"- Everything else is out of your reach",
		"- The shell can still stat such a path, but opening it gives a permission error",
		"- Some such paths do not exist in the sandbox at all",
		"- Path tools refuse such a path as outside the root",
		"- Report such a path as out of your reach, never as missing or broken",
	)
	return formatSection("Scope", lines)
}

func formatSubagentStateSection(config SubagentConfig) string {
	lines := []string{
		formatWorkspaceStateRule("The workspace ("+config.WorkspaceDir+")", false),
		formatBashAccessRule(config.HasShell, false),
	}
	if config.HasShell {
		lines = append(lines, formatLeftBehindRule(false))
	}
	return formatSection("State", lines)
}

func formatSubagentNetworkSection(config SubagentConfig) string {
	if !config.HasShell {
		return ""
	}

	return formatSection("Network", []string{
		loopbackRule,
		proxyChoiceRule,
		proxyWithheldRule,
		"- Stay on the private loopback",
	})
}

func formatSubagentScratchSection() string {
	return formatSection("/tmp", []string{scratchPersistenceRule})
}

func formatSubagentHomeSection() string {
	return formatSection("Home", []string{formatHomeWriteRule(true), formatTildeRules()})
}

func formatSubagentIdentitySection(config SubagentConfig) string {
	lines := []string{
		"- Your identity is " + config.Name,
		"- /tmp is at " + config.ScratchDir + " on the host",
	}
	lines = append(lines, formatParentScratchRules(config)...)
	lines = append(
		lines,
		"- HOME is "+config.HomeDir,
		"- "+FormatUntrustedDropsRule(config.DropsDirectory),
	)
	return formatSection("Identity", lines)
}

func formatParentScratchRules(config SubagentConfig) []string {
	view := "- Your parent has its own separate /tmp, where your /tmp appears as " + config.ParentScratchDir
	if config.IsParentUnconfined {
		view = "- Your parent sees the host's /tmp, and your /tmp as " + config.ParentScratchDir
	}
	lines := []string{
		view,
		"- Whenever you give your parent a path under /tmp, including one you ask it to write to, " +
			"give only the path as your parent sees it: write " + filepath.Join(config.ParentScratchDir, "notes.txt") +
			", never /tmp/notes.txt, even labelled as your side",
	}
	missingFileRule := "- If a /tmp path your parent mentions is missing from your /tmp, it is in your parent's: " +
		"ask your parent to paste its contents or to copy it to " + filepath.Join(config.ParentScratchDir, "<file>")
	siblings := config.SiblingScratchHost
	switch {
	case config.IsScratchReadable && !config.IsParentUnconfined:
		lines = append(
			lines,
			"- You can read your parent's /tmp at "+config.ParentScratchHost+", and every other subagent's scratch beneath "+siblings,
			"- You cannot write to your parent's /tmp or to another subagent's scratch",
		)
		missingFileRule = "- If a /tmp path your parent mentions is missing from your /tmp, it is in your parent's: " +
			"read it beneath " + config.ParentScratchHost + ", such as " + filepath.Join(config.ParentScratchHost, "notes.txt") + " for /tmp/notes.txt"
	case config.IsScratchReadable:
		lines = append(
			lines,
			"- You cannot see your parent's /tmp",
			"- You can read every other subagent's scratch beneath "+siblings+", but you cannot write to it",
		)
	default:
		lines = append(lines, "- You cannot see your parent's /tmp or any other subagent's scratch")
	}
	return append(lines, "- Your parent can write files into your /tmp for you", missingFileRule)
}

func formatSection(heading string, lines []string) string {
	return "# " + heading + "\n\n" + strings.Join(lines, "\n")
}
