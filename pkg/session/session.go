package session

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"crdx.org/oh/internal/format"
	"crdx.org/oh/pkg/agent"
)

const journalTailChunk = 64 << 10

const (
	JournalFormat = 24
	MetaFormat    = 3
)

var ErrMetaOutOfDate = errors.New("listing metadata is in another format")

type metaFormatError struct {
	storedFormat int
}

func (self metaFormatError) Error() string {
	if self.storedFormat > MetaFormat {
		return fmt.Sprintf("%s: %s", ErrMetaOutOfDate, format.Check(self.storedFormat, MetaFormat))
	}
	return fmt.Sprintf("%s (format %d, not %d)", ErrMetaOutOfDate, self.storedFormat, MetaFormat)
}

func (self metaFormatError) Unwrap() []error {
	if self.storedFormat > MetaFormat {
		return []error{ErrMetaOutOfDate, format.ErrNewer}
	}
	return []error{ErrMetaOutOfDate}
}

type Kind string

const (
	Head            Kind = "head"
	Event           Kind = "event"
	Item            Kind = "item"
	TurnCompletion  Kind = "turn_completion"
	TurnAbandonment Kind = "turn_abandonment"
)

type Line struct {
	Kind Kind      `json:"kind"`
	Time time.Time `json:"time"`

	Version int `json:"version,omitempty"`

	Turn *TurnSummary `json:"turn,omitempty"`

	ID      string          `json:"id,omitempty"`
	Name    string          `json:"name,omitempty"`
	Meta    json.RawMessage `json:"meta,omitempty"`
	Event   *agent.Event    `json:"event,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type Writer struct {
	file        *os.File
	lock        *Lock
	directory   string
	id          string
	name        string
	startedAt   time.Time
	journalMeta json.RawMessage
	listingData json.RawMessage
	listingMeta Meta
	onPersist   func()
}

func Create(directory string, journalMeta json.RawMessage, listingData json.RawMessage) (*Writer, error) {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}

	name, err := newName(directory)
	if err != nil {
		return nil, err
	}

	return newWriter(directory, name, journalMeta, listingData), nil
}

func newWriter(directory string, name string, journalMeta json.RawMessage, listingData json.RawMessage) *Writer {
	return &Writer{
		directory:   directory,
		id:          newID(),
		name:        name,
		journalMeta: slices.Clone(journalMeta),
		listingData: slices.Clone(listingData),
	}
}

var ErrInUse = errors.New("the session is already open elsewhere")

var ErrNotFound = errors.New("no session named")

type Lock struct {
	sessionDir  *os.File
	journalFile *os.File
}

func openSessionDir(directory string, name string) (*os.File, error) {
	sessionDir, err := os.Open(Dir(directory, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, missing(directory, name)
	}
	return sessionDir, err
}

func missing(directory string, name string) error {
	if IsArchived(directory, name) {
		return fmt.Errorf("%w %q, so restore it with oh -r %s --force", ErrArchived, name, name)
	}
	return fmt.Errorf("%w %q", ErrNotFound, name)
}

func openJournal(directory string, name string, flag int) (*os.File, error) {
	file, err := os.OpenFile(journalPath(directory, name), flag, 0o600)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, missing(directory, name)
	}
	return file, err
}

func openStoredFile(directory string, name string, fileName string) (io.ReadCloser, error) {
	file, err := os.Open(filepath.Join(Dir(directory, name), fileName)) //nolint:gosec // a path built from a validated session name
	if err == nil {
		return file, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if IsArchived(directory, name) {
		return openArchivedFile(ArchivePath(directory, name), path.Join(name, fileName))
	}

	return nil, fmt.Errorf("%w %q", ErrNotFound, name)
}

func OpenJournal(directory string, name string) (io.ReadCloser, error) {
	if err := validateName(name); err != nil {
		return nil, err
	}

	return openStoredFile(directory, name, journalName)
}

func AcquireLock(directory string, name string) (*Lock, error) {
	return acquireLock(directory, name, os.O_RDONLY)
}

func acquireLock(directory string, name string, journalFlag int) (*Lock, error) {
	if err := validateName(name); err != nil {
		return nil, err
	}

	sessionDir, err := openSessionDir(directory, name)
	if err != nil {
		return nil, err
	}
	if err := lockFile(sessionDir); err != nil {
		_ = sessionDir.Close()
		return nil, err
	}

	journal, err := openJournal(directory, name, journalFlag)
	if err != nil {
		_ = sessionDir.Close()
		return nil, err
	}
	if err := lockFile(journal); err != nil {
		_ = journal.Close()
		_ = sessionDir.Close()
		return nil, err
	}

	return &Lock{sessionDir: sessionDir, journalFile: journal}, nil
}

func (self *Lock) Release() error {
	return errors.Join(self.journalFile.Close(), self.sessionDir.Close())
}

func IsInUse(directory string, name string) (bool, error) {
	if IsArchived(directory, name) {
		return false, nil
	}

	heldLock, err := AcquireLock(directory, name)
	if errors.Is(err, ErrInUse) {
		return true, nil
	}
	if err != nil {
		return false, err
	}

	return false, heldLock.Release()
}

func Open(directory string, name string) (*Writer, error) {
	heldLock, err := acquireLock(directory, name, os.O_WRONLY|os.O_APPEND)
	if err != nil {
		return nil, err
	}

	head, err := readHead(directory, name)
	if err != nil {
		_ = heldLock.Release()
		return nil, err
	}
	if err := format.Require(formatOf(head), JournalFormat); err != nil {
		_ = heldLock.Release()
		return nil, fmt.Errorf("session %s: journal %w", name, err)
	}
	listingMeta, err := ReadMeta(directory, name)
	if err != nil {
		_ = heldLock.Release()
		return nil, err
	}
	if _, err := endJournalCleanly(journalPath(directory, name), heldLock.journalFile); err != nil {
		_ = heldLock.Release()
		return nil, fmt.Errorf("session %s: %w", name, err)
	}

	return &Writer{
		file:        heldLock.journalFile,
		lock:        heldLock,
		directory:   directory,
		id:          head.ID,
		name:        name,
		startedAt:   head.Time,
		journalMeta: slices.Clone(head.Meta),
		listingMeta: *listingMeta,
	}, nil
}

func lockFile(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return ErrInUse
	}
	return err
}

func (self *Writer) OnPersist(callback func()) {
	self.onPersist = callback
}

func (self *Writer) SetMeta(journalMeta json.RawMessage, listingData json.RawMessage) error {
	if self.file != nil {
		return errors.New("cannot change meta after the session has been stored")
	}

	self.journalMeta = slices.Clone(journalMeta)
	self.listingData = slices.Clone(listingData)
	return nil
}

func (self *Writer) Event(event agent.Event) (time.Time, error) {
	writtenAt, err := self.write(Line{Kind: Event, Event: &event})
	if err != nil {
		return writtenAt, err
	}

	self.listingMeta.takeEvent(event, writtenAt)
	return writtenAt, writeMeta(self.directory, self.listingMeta)
}

func (self *Writer) Item(payload json.RawMessage) error {
	writtenAt, err := self.write(Line{Kind: Item, Payload: payload})
	if err != nil {
		return err
	}

	self.listingMeta.TouchedAt = writtenAt
	return writeMeta(self.directory, self.listingMeta)
}

type TurnSummary struct {
	Took        time.Duration `json:"took,omitempty"`
	InputTokens int           `json:"input_tokens,omitempty"`
}

func (self *Writer) CompleteTurn(summary TurnSummary) error {
	writtenAt, err := self.write(Line{Kind: TurnCompletion, Turn: &summary})
	if err != nil {
		return err
	}
	return self.commitTurn(writtenAt)
}

func (self *Writer) AbandonTurn() error {
	writtenAt, err := self.write(Line{Kind: TurnAbandonment})
	if err != nil {
		return err
	}
	return self.commitTurn(writtenAt)
}

func (self *Writer) Name() string                 { return self.name }
func (self *Writer) ID() string                   { return self.id }
func (self *Writer) JournalMeta() json.RawMessage { return slices.Clone(self.journalMeta) }
func (self *Writer) Started() time.Time           { return self.startedAt }
func (self *Writer) IsPersisted() bool            { return self.file != nil }
func (self *Writer) EnsurePersisted() error       { return self.ensureOpen() }

func (self *Writer) Close() error {
	if self.file == nil {
		return nil
	}
	if self.lock == nil {
		return self.file.Close()
	}

	return self.lock.Release()
}

func (self *Writer) commitTurn(writtenAt time.Time) error {
	if err := self.file.Sync(); err != nil {
		return fmt.Errorf("sync session journal: %w", err)
	}

	self.listingMeta.TouchedAt = writtenAt
	return writeMeta(self.directory, self.listingMeta)
}

func (self *Writer) write(line Line) (time.Time, error) {
	if err := self.ensureOpen(); err != nil {
		return time.Time{}, err
	}
	return self.record(line)
}

func (self *Writer) ensureOpen() error {
	if self.file != nil {
		return nil
	}

	directory := Dir(self.directory, self.name)
	if err := os.Mkdir(directory, 0o700); err != nil {
		return err
	}
	if IsArchived(self.directory, self.name) {
		_ = os.Remove(directory)
		return fmt.Errorf("%w %q", ErrArchived, self.name)
	}

	sessionDir, err := openSessionDir(self.directory, self.name)
	if err != nil {
		_ = os.Remove(directory)
		return err
	}
	if err := lockFile(sessionDir); err != nil {
		_ = sessionDir.Close()
		_ = os.Remove(directory)
		return err
	}

	file, err := os.OpenFile(journalPath(self.directory, self.name), os.O_WRONLY|os.O_CREATE|os.O_EXCL|os.O_APPEND, 0o600)
	if err != nil {
		_ = sessionDir.Close()
		_ = os.Remove(directory)
		return err
	}

	if err := lockFile(file); err != nil {
		_ = file.Close()
		_ = sessionDir.Close()
		_ = os.Remove(file.Name())
		_ = os.Remove(directory)
		return err
	}
	self.file = file
	self.lock = &Lock{sessionDir: sessionDir, journalFile: file}

	startedAt, err := self.record(Line{Kind: Head, Version: JournalFormat, ID: self.id, Name: self.name, Meta: self.journalMeta})
	if err != nil {
		_ = self.lock.Release()
		_ = os.Remove(file.Name())
		_ = os.Remove(directory)
		self.file = nil
		self.lock = nil
		return err
	}
	self.startedAt = startedAt
	self.listingMeta = Meta{
		Name:      self.name,
		Data:      slices.Clone(self.listingData),
		StartedAt: startedAt,
		TouchedAt: startedAt,
	}
	if err := writeMeta(self.directory, self.listingMeta); err != nil {
		_ = self.lock.Release()
		_ = os.Remove(file.Name())
		_ = os.Remove(directory)
		self.file = nil
		self.lock = nil
		return err
	}

	if self.onPersist != nil {
		self.onPersist()
	}

	return nil
}

func (self *Writer) record(line Line) (time.Time, error) {
	line.Time = time.Now()
	encodedLine, err := json.Marshal(line)
	if err != nil {
		return line.Time, err
	}

	encodedLine = append(encodedLine, '\n')
	n, err := self.file.Write(encodedLine)
	if err == nil && n != len(encodedLine) {
		return line.Time, io.ErrShortWrite
	}
	return line.Time, err
}

type Session struct {
	Name              string
	ID                string
	Meta              json.RawMessage
	StartedAt         time.Time
	TouchedAt         time.Time
	Events            []agent.Event
	Items             []json.RawMessage
	TurnCompletions   int
	Turns             []TurnSummary
	HasIncompleteTurn bool
	HasAbandonedTurn  bool
	CacheReading      agent.CacheReading

	committedItems        int
	committedCacheReading agent.CacheReading
}

func Read(directory string, name string) (*Session, error) {
	storedSession := &Session{Name: name}
	if err := Records(directory, name, func(line Line) error {
		storedSession.take(line)
		return nil
	}); err != nil {
		return nil, err
	}
	return storedSession, nil
}

func Records(directory string, name string, visit func(Line) error) error {
	return records(directory, name, true, visit)
}

func records(directory string, name string, allowsIncompleteTail bool, visit func(Line) error) error {
	if err := validateName(name); err != nil {
		return err
	}

	file, err := OpenJournal(directory, name)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()

	_, err = readRecords(name, file, allowsIncompleteTail, visit)
	return err
}

func readRecords(
	name string,
	source io.Reader,
	allowsIncompleteTail bool,
	visit func(Line) error,
) (bool, error) {
	reader := bufio.NewReaderSize(source, 8192)
	hasSeenHead := false
	lineNumber := 0

	for {
		encodedLine, readErr := reader.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return false, fmt.Errorf("session %s: could not read journal line %d: %w", name, lineNumber+1, readErr)
		}
		if len(encodedLine) == 0 && errors.Is(readErr, io.EOF) {
			break
		}

		lineNumber++
		hasTrailingNewline := encodedLine[len(encodedLine)-1] == '\n'
		encodedLine = bytes.TrimSuffix(encodedLine, []byte{'\n'})

		var line Line
		err := json.Unmarshal(encodedLine, &line)
		if err != nil && allowsIncompleteTail && errors.Is(readErr, io.EOF) && !hasTrailingNewline && isIncompleteJSON(encodedLine) {
			if !hasSeenHead {
				return false, errors.New("session has no complete head")
			}
			return true, nil
		}
		if err != nil {
			return false, fmt.Errorf("session %s: malformed journal line %d: %w", name, lineNumber, err)
		}

		if !hasSeenHead {
			if line.Kind != Head {
				return false, errors.New("session does not start with a head")
			}
			if err := format.Require(formatOf(line), JournalFormat); err != nil {
				return false, fmt.Errorf("session %s: journal %w", name, err)
			}
			hasSeenHead = true
		} else if line.Kind == Head {
			return false, errors.New("session contains more than one head")
		}

		if err := visit(line); err != nil {
			return false, err
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}

	if !hasSeenHead {
		return false, errors.New("session has no complete head")
	}
	return false, nil
}

func isIncompleteJSON(data []byte) bool {
	var value json.RawMessage
	err := json.NewDecoder(bytes.NewReader(data)).Decode(&value)
	return errors.Is(err, io.ErrUnexpectedEOF)
}

func (self *Session) take(line Line) {
	if self.StartedAt.IsZero() {
		self.StartedAt = line.Time
	}
	self.TouchedAt = line.Time

	switch line.Kind {
	case Head:
		self.ID = line.ID
		self.Meta = line.Meta
	case Event:
		if line.Event != nil {
			self.Events = append(self.Events, *line.Event)
			if belongsToTurn(line.Event.Kind) {
				self.HasIncompleteTurn = true
			}
			self.takeCacheReading(*line.Event, line.Time)
		}
	case Item:
		self.Items = append(self.Items, line.Payload)
		self.HasIncompleteTurn = true
	case TurnCompletion:
		self.TurnCompletions++
		self.committedItems = len(self.Items)
		self.committedCacheReading = self.CacheReading
		self.HasIncompleteTurn = false
		self.HasAbandonedTurn = false
		if line.Turn != nil {
			self.Turns = append(self.Turns, *line.Turn)
		}
	case TurnAbandonment:
		self.Items = self.Items[:self.committedItems]
		self.CacheReading = self.committedCacheReading
		self.HasIncompleteTurn = false
		self.HasAbandonedTurn = true
	}
}

func belongsToTurn(kind agent.Kind) bool {
	switch kind {
	case agent.UserMessageEvent, agent.SilentTurnEvent, agent.PrefixRewriteEvent, agent.CacheRebuildEvent,
		agent.ModelReasoningEvent, agent.ModelMessageEvent, agent.ToolCallRequestEvent,
		agent.ToolCallResultEvent, agent.InterruptionEvent, agent.RetryingEvent, agent.FailureEvent:
		return true
	case agent.StartupEvent, agent.StateChangeEvent:
		return false
	}

	return false
}

func (self *Session) takeCacheReading(event agent.Event, writtenAt time.Time) {
	if event.Kind == agent.CacheRebuildEvent || event.Usage == nil || event.Usage.Cache == nil {
		return
	}

	self.CacheReading = agent.CacheReading{ReadTokens: event.Usage.Cache.ReadTokens, At: writtenAt}
}

type Meta struct {
	Version   int             `json:"version"`
	Name      string          `json:"name"`
	Data      json.RawMessage `json:"data,omitempty"`
	StartedAt time.Time       `json:"started"`
	TouchedAt time.Time       `json:"touched"`
	Title     string          `json:"title,omitempty"`
	Messages  int             `json:"messages"`
}

func (self *Meta) takeEvent(event agent.Event, writtenAt time.Time) {
	self.TouchedAt = writtenAt

	if event.Kind == agent.StateChangeEvent {
		if title, isTitle := agent.TitleFromEvent(event); isTitle {
			self.Title = title
		}
		return
	}

	if event.Kind != agent.UserMessageEvent && event.Kind != agent.ModelMessageEvent {
		return
	}

	self.Messages++
	if self.Title == "" && event.Kind == agent.UserMessageEvent {
		self.Title = event.Text
	}
}

func ReadMeta(directory string, name string) (*Meta, error) {
	if err := validateName(name); err != nil {
		return nil, err
	}

	file, err := os.Open(metaPath(directory, name))
	if errors.Is(err, fs.ErrNotExist) && IsArchived(directory, name) {
		return ArchivedMeta(directory, name)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w %q", ErrNotFound, name)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	encodedMeta, err := io.ReadAll(io.LimitReader(file, maxHeadLine))
	if err != nil {
		return nil, err
	}

	return decodeMeta(encodedMeta, name)
}

func decodeMeta(encodedMeta []byte, name string) (*Meta, error) {
	storedFormat, err := format.ReadJSON(encodedMeta)
	if err != nil {
		return nil, err
	}
	if storedFormat != MetaFormat {
		return nil, metaFormatError{storedFormat: storedFormat}
	}

	var meta Meta
	if err := json.Unmarshal(encodedMeta, &meta); err != nil {
		return nil, err
	}
	if meta.Name != name {
		return nil, errors.New("session metadata names another session")
	}
	return &meta, nil
}

func ListMeta(directory string) ([]*Meta, error) {
	names, err := StoredNames(directory)
	if err != nil {
		return nil, err
	}

	metadata := make([]*Meta, 0, len(names))
	for _, name := range names {
		meta, err := ReadMeta(directory, name)
		if err != nil {
			return nil, fmt.Errorf("could not read session %s metadata: %w", name, err)
		}
		metadata = append(metadata, meta)
	}

	slices.SortFunc(metadata, func(first, second *Meta) int {
		if order := second.TouchedAt.Compare(first.TouchedAt); order != 0 {
			return order
		}
		return strings.Compare(second.Name, first.Name)
	})
	return metadata, nil
}

func ReadMetaFromJournal(directory string, name string, listingData json.RawMessage) (*Meta, error) {
	storedSession, err := Read(directory, name)
	if err != nil {
		return nil, err
	}

	return MetaFromSession(storedSession, listingData), nil
}

func MetaFromSession(storedSession *Session, listingData json.RawMessage) *Meta {
	meta := Meta{
		Version:   MetaFormat,
		Name:      storedSession.Name,
		Data:      slices.Clone(listingData),
		StartedAt: storedSession.StartedAt,
		TouchedAt: storedSession.TouchedAt,
	}
	for _, event := range storedSession.Events {
		meta.takeEvent(event, storedSession.TouchedAt)
	}

	return &meta
}

func RebuildMeta(directory string, name string, listingData json.RawMessage) error {
	storedSession, err := Read(directory, name)
	if err != nil {
		return err
	}
	return RebuildMetaFromSession(directory, storedSession, listingData)
}

func RebuildMetaFromSession(directory string, storedSession *Session, listingData json.RawMessage) error {
	return writeMeta(directory, *MetaFromSession(storedSession, listingData))
}

func writeMeta(directory string, meta Meta) error {
	meta.Version = MetaFormat

	encodedMeta, err := json.Marshal(meta)
	if err != nil {
		return err
	}

	sessionDir := Dir(directory, meta.Name)
	file, err := os.CreateTemp(sessionDir, "meta-*.json")
	if err != nil {
		return err
	}
	temporaryPath := file.Name()
	defer func() {
		_ = file.Close()
		_ = os.Remove(temporaryPath)
	}()

	if _, err := file.Write(encodedMeta); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Chmod(temporaryPath, 0o600); err != nil {
		return err
	}
	return os.Rename(temporaryPath, metaPath(directory, meta.Name))
}

type Entry struct {
	Name       string
	ID         string
	StartedAt  time.Time
	Format     int
	IsArchived bool
}

func Entries(directory string) ([]Entry, error) {
	storedNames, archivedNames, err := ListNames(directory)
	if err != nil {
		return nil, err
	}

	entries := make([]Entry, 0, len(storedNames)+len(archivedNames))
	entries = appendEntries(entries, directory, storedNames, false)
	entries = appendEntries(entries, directory, archivedNames, true)

	return sortedEntries(entries), nil
}

func AllNames(directory string) ([]string, error) {
	storedNames, archivedNames, err := ListNames(directory)
	if err != nil {
		return nil, err
	}

	return append(storedNames, archivedNames...), nil
}

func sortedEntries(entries []Entry) []Entry {
	slices.SortFunc(entries, func(first, second Entry) int {
		if order := first.StartedAt.Compare(second.StartedAt); order != 0 {
			return order
		}
		return strings.Compare(first.Name, second.Name)
	})

	return entries
}

func appendEntries(entries []Entry, directory string, names []string, isArchived bool) []Entry {
	for _, name := range names {
		head, err := HeadSummary(directory, name)
		if err != nil {
			continue
		}
		entries = append(entries, Entry{
			Name:       name,
			ID:         head.ID,
			StartedAt:  head.Time,
			Format:     formatOf(head),
			IsArchived: isArchived,
		})
	}

	return entries
}

func formatOf(head Line) int {
	if head.Version == 0 {
		return 1
	}

	return head.Version
}

func Outdated(directory string) ([]string, error) {
	return namesInFormat(directory, func(storedFormat int) bool { return storedFormat < JournalFormat })
}

func Ahead(directory string) ([]string, error) {
	return namesInFormat(directory, func(storedFormat int) bool { return storedFormat > JournalFormat })
}

func namesInFormat(directory string, isWanted func(storedFormat int) bool) ([]string, error) {
	entries, err := Entries(directory)
	if err != nil {
		return nil, err
	}

	var names []string
	for _, entry := range entries {
		if isWanted(entry.Format) || !entry.IsArchived && hasChildInFormat(directory, entry.Name, isWanted) {
			names = append(names, entry.Name)
		}
	}

	return names, nil
}

func hasChildInFormat(directory string, name string, isWanted func(storedFormat int) bool) bool {
	children, err := Entries(ChildrenDir(directory, name))
	if err != nil {
		return false
	}
	return slices.ContainsFunc(children, func(child Entry) bool { return isWanted(child.Format) })
}

func StoredNames(directory string) ([]string, error) {
	storedNames, _, err := ListNames(directory)
	return storedNames, err
}

func ListNames(directory string) ([]string, []string, error) {
	found, err := os.ReadDir(directory)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil
		}
		return nil, nil, err
	}

	var storedNames, archivedNames []string
	for _, candidate := range found {
		if candidate.IsDir() {
			if validateName(candidate.Name()) == nil {
				storedNames = append(storedNames, candidate.Name())
			}
			continue
		}
		name, isArchive := strings.CutSuffix(candidate.Name(), ArchiveSuffix)
		if isArchive && validateName(name) == nil {
			archivedNames = append(archivedNames, name)
		}
	}
	slices.Sort(archivedNames)

	return storedNames, archivedNames, nil
}

func HeadSummary(directory string, name string) (Line, error) {
	if err := validateName(name); err != nil {
		return Line{}, err
	}

	file, err := os.Open(journalPath(directory, name))
	if errors.Is(err, fs.ErrNotExist) && IsArchived(directory, name) {
		return archivedHeadSummary(directory, name)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return Line{}, fmt.Errorf("%w %q", ErrNotFound, name)
	}
	if err != nil {
		return Line{}, err
	}
	defer func() { _ = file.Close() }()

	return readHeadSummary(file)
}

func readHeadSummary(file io.Reader) (Line, error) {
	decoder := json.NewDecoder(bufio.NewReaderSize(file, 8192))
	if _, err := decoder.Token(); err != nil {
		return Line{}, err
	}

	var head Line
	for decoder.More() {
		fieldToken, err := decoder.Token()
		if err != nil {
			return Line{}, err
		}
		field, _ := fieldToken.(string)

		var target any
		switch field {
		case "kind":
			target = &head.Kind
		case "time":
			target = &head.Time
		case "version":
			target = &head.Version
		case "id":
			target = &head.ID
		case "name":
			target = &head.Name
		default:
			return head, nil
		}
		if err := decoder.Decode(target); err != nil {
			return Line{}, err
		}
	}

	return head, nil
}

func readHead(directory string, name string) (Line, error) {
	file, err := OpenJournal(directory, name)
	if err != nil {
		return Line{}, err
	}
	defer func() { _ = file.Close() }()

	lines := bufio.NewScanner(file)
	lines.Buffer(nil, maxHeadLine)
	if !lines.Scan() {
		if err := lines.Err(); err != nil {
			return Line{}, err
		}
		return Line{}, errors.New("session has no complete head")
	}

	var line Line
	if err := json.Unmarshal(lines.Bytes(), &line); err != nil {
		return Line{}, err
	}
	if line.Kind != Head {
		return Line{}, errors.New("session does not start with a head")
	}
	return line, nil
}

func List(directory string) ([]*Session, error) {
	entries, err := Entries(directory)
	if err != nil {
		return nil, err
	}

	var sessions []*Session
	for _, entry := range entries {
		if storedSession, err := Read(directory, entry.Name); err == nil {
			sessions = append(sessions, storedSession)
		}
	}

	slices.SortFunc(sessions, func(first, second *Session) int {
		if order := second.TouchedAt.Compare(first.TouchedAt); order != 0 {
			return order
		}
		return strings.Compare(second.Name, first.Name)
	})
	return sessions, nil
}

const (
	journalName = "session.jsonl"
	metaName    = "meta.json"
	maxHeadLine = 64 << 20
)

func Dir(directory string, name string) string {
	return filepath.Join(directory, name)
}

func Exists(directory string, name string) bool {
	if validateName(name) != nil {
		return false
	}

	if journal, err := os.Stat(journalPath(directory, name)); err == nil && journal.Mode().IsRegular() {
		return true
	}

	return IsArchived(directory, name)
}

func JournalPath(directory string, name string) string {
	return journalPath(directory, name)
}

func journalPath(directory string, name string) string {
	return filepath.Join(Dir(directory, name), journalName)
}

func metaPath(directory string, name string) string {
	return filepath.Join(Dir(directory, name), metaName)
}

func IsName(name string) bool {
	return namePattern.MatchString(name)
}

func validateName(name string) error {
	if !IsName(name) {
		return fmt.Errorf("invalid session name %q", name)
	}
	return nil
}

func newID() string {
	var id [16]byte
	var stamp [8]byte
	_, _ = rand.Read(id[:])
	binary.BigEndian.PutUint64(stamp[:], uint64(time.Now().UnixMilli()))
	copy(id[:6], stamp[2:])
	id[6] = 0x70 | id[6]&0x0f
	id[8] = 0x80 | id[8]&0x3f
	return encode(id)
}

const (
	digits   = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	base     = uint32(len(digits))
	idLength = 22
)

func encode(id [16]byte) string {
	out := [idLength]byte{}
	number := [16]uint32{}
	for i, value := range id {
		number[i] = uint32(value)
	}

	for position := idLength - 1; position >= 0; position-- {
		carry := uint32(0)
		for i, value := range number {
			carry = carry<<8 | value
			number[i] = carry / base
			carry %= base
		}
		out[position] = digits[carry]
	}
	return string(out[:])
}

func RepairJournalTail(directory string, name string) (bool, error) {
	if err := validateName(name); err != nil {
		return false, err
	}

	path := journalPath(directory, name)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600) //nolint:gosec // a path built from a validated session name
	if err != nil {
		return false, err
	}
	isChanged, repairError := endJournalCleanly(path, file)
	return isChanged, errors.Join(repairError, file.Close())
}

func endJournalCleanly(path string, journalFile *os.File) (bool, error) {
	tail, tailStart, err := journalTail(path)
	if err != nil || tail == nil {
		return false, err
	}

	switch {
	case json.Valid(tail):
		_, err = journalFile.Write([]byte{'\n'})
	case isIncompleteJSON(tail):
		err = journalFile.Truncate(tailStart)
	default:
		return false, errors.New("the final journal record is malformed rather than incomplete")
	}
	if err == nil {
		err = journalFile.Sync()
	}
	return err == nil, err
}

func journalTail(path string) ([]byte, int64, error) {
	file, err := os.Open(path) //nolint:gosec // a path built from a validated session name
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		return nil, 0, err
	}

	var tail []byte
	end := info.Size()
	for end > 0 {
		start := max(end-journalTailChunk, 0)
		chunk := make([]byte, end-start)
		if _, err := file.ReadAt(chunk, start); err != nil {
			return nil, 0, err
		}
		if lastNewline := bytes.LastIndexByte(chunk, '\n'); lastNewline >= 0 {
			tail = slices.Concat(chunk[lastNewline+1:], tail)
			if len(tail) == 0 {
				return nil, 0, nil
			}
			return tail, start + int64(lastNewline) + 1, nil
		}
		tail = slices.Concat(chunk, tail)
		end = start
	}

	if len(tail) == 0 {
		return nil, 0, nil
	}
	return tail, 0, nil
}
