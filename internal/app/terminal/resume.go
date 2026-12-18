package terminal

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"crdx.org/oh/pkg/ui/tty"
)

const (
	ResumeTokenVariable = "OSC7577_TOKEN" //nolint:gosec // the name of the variable, not its value

	resumeOpener        = "\x1b]7577;"
	resumeCloser        = "\x1b\\"
	minimumTokenLength  = 22
	maximumTokenLength  = 64
	maximumReportLength = 2048
	maximumArguments    = 64
)

type resume struct {
	token     string
	command   []string
	processID int
	getNow    func() time.Time
	isActive  bool
}

func TakeResumeToken() string {
	token := os.Getenv(ResumeTokenVariable)
	_ = os.Unsetenv(ResumeTokenVariable)
	if !isResumeToken(token) {
		return ""
	}

	return token
}

func isResumeToken(token string) bool {
	if len(token) < minimumTokenLength || len(token) > maximumTokenLength {
		return false
	}

	return !strings.ContainsFunc(token, func(character rune) bool {
		return !isTokenCharacter(character)
	})
}

func isTokenCharacter(character rune) bool {
	return character >= 'a' && character <= 'z' ||
		character >= 'A' && character <= 'Z' ||
		character >= '0' && character <= '9' ||
		character == '_' || character == '-'
}

func (self *Terminal) OfferResume(token string, command []string) {
	if token == "" || !tty.Is(self.writer) {
		return
	}

	self.resume = &resume{
		token:     token,
		command:   command,
		processID: os.Getpid(),
		getNow:    time.Now,
	}
}

func (self *Terminal) IsResumeOwed() bool {
	return self.resume != nil && !self.resume.isActive
}

func (self *Terminal) ReportResume() {
	if self.resume == nil || self.resume.isActive {
		return
	}

	report, isValid := resumeReport(self.resume.token, self.resume.processID, self.resume.getNow(), self.resume.command, self.workspaceDir)
	if !isValid {
		self.resume = nil
		return
	}

	self.resume.isActive = true
	_, _ = io.WriteString(self.writer, report)
}

func (self *Terminal) ClearResume() {
	if self.resume == nil || !self.resume.isActive {
		return
	}

	_, _ = io.WriteString(self.writer, resumeClear(self.resume.token, self.resume.processID, self.resume.getNow()))
	self.resume = nil
}

func resumeReport(token string, processID int, now time.Time, command []string, directory string) (string, bool) {
	if len(command) == 0 || len(command) > maximumArguments || !isResumeProgram(command[0]) || !filepath.IsAbs(directory) {
		return "", false
	}

	elements := make([]string, 0, len(command))
	for _, argument := range command {
		if !isResumeText(argument) {
			return "", false
		}
		elements = append(elements, base64.StdEncoding.EncodeToString([]byte(argument)))
	}
	if !isResumeText(directory) {
		return "", false
	}

	body := fmt.Sprintf(
		"pid=%d:time=%d:argv=%s:cwd=%s",
		processID,
		now.Unix(),
		strings.Join(elements, ","),
		base64.StdEncoding.EncodeToString([]byte(directory)),
	)
	report := signedResume(token, body)

	return report, len(report) <= maximumReportLength
}

func resumeClear(token string, processID int, now time.Time) string {
	return signedResume(token, fmt.Sprintf("pid=%d:time=%d:clear=1", processID, now.Unix()))
}

func signedResume(token string, body string) string {
	digest := sha256.Sum256([]byte(body + ":" + token))
	return resumeOpener + body + ":mac=" + hex.EncodeToString(digest[:]) + resumeCloser
}

func isResumeProgram(program string) bool {
	if filepath.IsAbs(program) {
		return true
	}

	return program != "" && !strings.HasPrefix(program, "-") && !strings.Contains(program, "/")
}

func isResumeText(text string) bool {
	return !strings.ContainsFunc(text, unicode.IsControl) && strings.ToValidUTF8(text, "") == text
}
