package session

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

var ErrIncompleteJournalTail = errors.New("journal ends with an incomplete record")

type Inspection struct {
	Session           *Session
	Meta              *Meta
	MetaError         error
	IsInUse           bool
	HasIncompleteTail bool
	HasTranscript     bool
}

func Check(directory string, name string) error {
	inspection, err := Inspect(directory, name)
	if err != nil {
		return err
	}
	if inspection.IsInUse {
		return nil
	}
	if inspection.HasIncompleteTail {
		return fmt.Errorf("session %s: %w", name, ErrIncompleteJournalTail)
	}
	if inspection.MetaError != nil {
		return fmt.Errorf("listing metadata: %w", inspection.MetaError)
	}
	return nil
}

func Inspect(directory string, name string) (*Inspection, error) {
	if err := validateName(name); err != nil {
		return nil, err
	}

	storedInfo, storedError := os.Lstat(BuildDir(directory, name))
	isStored := storedError == nil
	if storedError != nil && !errors.Is(storedError, fs.ErrNotExist) {
		return nil, storedError
	}

	switch {
	case !isStored:
		return nil, buildMissingError(name)
	case !storedInfo.IsDir():
		return nil, errors.New("the stored session is not a directory")
	}

	heldLock, err := AcquireLock(directory, name)
	if errors.Is(err, ErrInUse) {
		return &Inspection{IsInUse: true}, nil
	}
	if err != nil {
		return nil, err
	}
	inspection, inspectError := inspectStored(directory, name)
	releaseError := heldLock.Release()
	if err := errors.Join(inspectError, releaseError); err != nil {
		return nil, err
	}
	return inspection, nil
}

func inspectStored(directory string, name string) (*Inspection, error) {
	if err := checkStoredFiles(directory, name); err != nil {
		return nil, err
	}

	journal, err := os.Open(buildJournalPath(directory, name))
	if err != nil {
		return nil, err
	}
	storedSession, hasIncompleteTail, readError := inspectJournal(name, journal)
	closeError := journal.Close()
	if err := errors.Join(readError, closeError); err != nil {
		return nil, err
	}

	meta, metaError := readMetaPath(buildMetaPath(directory, name), name)
	transcriptInfo, transcriptError := os.Lstat(filepath.Join(BuildDir(directory, name), "chat.md"))
	hasTranscript := transcriptError == nil && transcriptInfo.Mode().IsRegular()
	if transcriptError != nil && !errors.Is(transcriptError, fs.ErrNotExist) {
		return nil, transcriptError
	}

	return &Inspection{
		Session:           storedSession,
		Meta:              meta,
		MetaError:         metaError,
		HasIncompleteTail: hasIncompleteTail,
		HasTranscript:     hasTranscript,
	}, nil
}

func inspectJournal(name string, source io.Reader) (*Session, bool, error) {
	storedSession := &Session{Name: name}
	lineNumber := 0
	hasIncompleteTail, err := readRecords(name, source, true, func(line Line) error {
		lineNumber++
		if err := validateLine(name, line); err != nil {
			return fmt.Errorf("session %s: journal line %d: %w", name, lineNumber, err)
		}
		storedSession.take(line)
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return storedSession, hasIncompleteTail, nil
}

func validateLine(name string, line Line) error {
	switch line.Kind {
	case Head:
		switch {
		case line.Name != name:
			return fmt.Errorf("head names session %q", line.Name)
		case line.ID == "":
			return errors.New("head has no ID")
		}
	case Event:
		if line.Event == nil {
			return errors.New("event has no payload")
		}
	case Item, TurnCompletion, TurnAbandonment:
	default:
		return fmt.Errorf("unknown record kind %q", line.Kind)
	}
	return nil
}

func readMetaPath(metaPath string, name string) (*Meta, error) {
	file, err := os.Open(metaPath) //nolint:gosec // a path built from a validated session name
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	encodedMeta, err := io.ReadAll(io.LimitReader(file, maxHeadLine+1))
	if err != nil {
		return nil, err
	}
	if len(encodedMeta) > maxHeadLine {
		return nil, errors.New("listing metadata is too large")
	}
	return decodeMeta(encodedMeta, name)
}

func checkStoredFiles(directory string, name string) error {
	info, err := os.Lstat(buildJournalPath(directory, name))
	if err != nil {
		return fmt.Errorf("%s: %w", journalName, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", journalName)
	}

	info, err = os.Lstat(buildMetaPath(directory, name))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s: %w", metaName, err)
	}
	if err == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", metaName)
	}
	return nil
}
