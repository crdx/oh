package sessions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"

	"crdx.org/oh/internal/app/location"
	"crdx.org/oh/internal/app/menu"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/preview"
	"crdx.org/oh/internal/app/sessions/picker"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/internal/util/diskutil"
	"crdx.org/oh/pkg/session"
	"crdx.org/oh/pkg/ui/style"
)

func Choose(directory string, workspace *work.Space, terminal *os.File, alternateScreen *menu.AlternateScreen) (string, error) {
	sessions, err := loadPickerSessions(directory, alternateScreen.GetOutput())
	if err != nil {
		return "", err
	}
	markOtherWorkspaces(sessions, workspace)

	if len(sessions) == 0 {
		return "", errors.New(tr.NoStoredConversations)
	}

	store := picker.Store{
		Sessions: sessions,
		Delete: func(storedSession *picker.Session) error {
			if err := session.Delete(directory, storedSession.Name); err != nil {
				return err
			}

			return diskutil.RemoveAll(location.GetTmpDir(storedSession.Name))
		},
		Read: func(storedSession *picker.Session, room int) ([]string, error) {
			return preview.Read(directory, storedSession.Name, room)
		},
		Measure: func(storedSession *picker.Session) int64 {
			return MeasureOccupied(session.BuildDir(directory, storedSession.Name))
		},
	}

	chosenSession, err := picker.Choose(store, terminal, alternateScreen)
	if errors.Is(err, menu.ErrCancelled) {
		return "", nil
	}
	if err != nil {
		return "", err
	}

	return chosenSession.Name, nil
}

func markOtherWorkspaces(sessions []*picker.Session, workspace *work.Space) {
	for _, storedSession := range sessions {
		storedSession.IsOtherWorkspace = !workspace.IsAt(storedSession.WorkspaceDir)
	}
}

func InWorkspace(sessions []*picker.Session, workspace *work.Space) []*picker.Session {
	chosenSessions := make([]*picker.Session, 0, len(sessions))
	for _, storedSession := range sessions {
		if workspace.IsAt(storedSession.WorkspaceDir) {
			chosenSessions = append(chosenSessions, storedSession)
		}
	}

	return chosenSessions
}

func MeasureOccupied(path string) int64 {
	occupiedBytes, err := diskutil.MeasureOccupied(path)
	if err != nil {
		return 0
	}

	return occupiedBytes
}

func ListSessionsInWorkspace(directory string, workspace *work.Space) ([]*picker.Session, error) {
	storedNames, err := session.ListStoredNames(directory)
	if err != nil {
		return nil, err
	}

	return listSessionsInWorkspace(directory, workspace, storedNames), nil
}

func ListNamesInWorkspace(directory string, workspace *work.Space) ([]string, error) {
	listings, err := ListSessionsInWorkspace(directory, workspace)
	if err != nil {
		return nil, err
	}
	return listSessionNames(listings), nil
}

func listSessionsInWorkspace(directory string, workspace *work.Space, names []string) []*picker.Session {
	readResults := readMetadata(directory, names)
	listedSessions := make([]*picker.Session, 0, len(names))
	for _, name := range names {
		result := readResults[name]
		if result.err != nil {
			continue
		}

		listing, isDescribed := describe(result.metadata)
		if !isDescribed {
			continue
		}

		listedSessions = append(listedSessions, listing)
	}

	sortNewestFirst(listedSessions)

	return InWorkspace(listedSessions, workspace)
}

func listSessionNames(chosenSessions []*picker.Session) []string {
	chosenNames := make([]string, 0, len(chosenSessions))
	for _, chosenSession := range chosenSessions {
		chosenNames = append(chosenNames, chosenSession.Name)
	}

	return chosenNames
}

type metadataResult struct {
	metadata *session.Meta
	err      error
}

func RefreshListings(directory string, screen io.Writer) error {
	storedNames, err := session.ListStoredNames(directory)
	if err != nil {
		return err
	}

	_, err = refreshMetadata(directory, screen, storedNames, ValidateFormats)
	return err
}

func RefreshListing(directory string, screen io.Writer, name string) error {
	if name == "" || !session.Exists(directory, name) {
		return nil
	}

	_, err := refreshMetadata(directory, screen, []string{name}, nil)
	return explainFormat(name, err)
}

func refreshMetadata(
	directory string,
	screen io.Writer,
	names []string,
	validate func(directory string) error,
) (map[string]metadataResult, error) {
	metadata := readMetadata(directory, names)
	stale := make([]string, 0)
	for _, name := range names {
		if metadata[name].err != nil {
			stale = append(stale, name)
		}
	}
	if len(stale) == 0 {
		return metadata, nil
	}

	if validate != nil {
		if formatError := validate(directory); formatError != nil {
			return nil, formatError
		}
	}

	rebuilt := 0
	for _, name := range stale {
		wasRebuilt, err := store.RebuildMetaIfIdle(directory, name)
		if err != nil {
			return nil, err
		}
		if wasRebuilt {
			rebuilt++
		}
		metadata[name] = readOneMetadata(directory, name)
	}
	if rebuilt > 0 {
		_, _ = fmt.Fprintln(screen, style.Subtle(tr.RebuildingSessionListing))
	}
	return metadata, nil
}

func readMetadata(directory string, names []string) map[string]metadataResult {
	results := make([]metadataResult, len(names))
	indexes := make(chan int)
	readerCount := min(len(names), runtime.GOMAXPROCS(0))
	var readers sync.WaitGroup
	for range readerCount {
		readers.Go(func() {
			for index := range indexes {
				results[index] = readOneMetadata(directory, names[index])
			}
		})
	}
	for index := range names {
		indexes <- index
	}
	close(indexes)
	readers.Wait()

	metadata := make(map[string]metadataResult, len(names))
	for index, name := range names {
		metadata[name] = results[index]
	}
	return metadata
}

func readOneMetadata(directory string, name string) metadataResult {
	storedMeta, err := session.ReadMeta(directory, name)
	return metadataResult{metadata: storedMeta, err: err}
}

func loadPickerSessions(directory string, screen io.Writer) ([]*picker.Session, error) {
	storedNames, err := session.ListStoredNames(directory)
	if err != nil {
		return nil, err
	}

	readResults, err := refreshMetadata(directory, screen, storedNames, ValidateFormats)
	if err != nil {
		return nil, err
	}

	storedMetadata, err := loadNamedMetadataFrom(directory, storedNames, readResults)
	if err != nil {
		return nil, err
	}
	if err := inspect(directory, storedMetadata); err != nil {
		return nil, err
	}

	return collectListings(storedMetadata), nil
}

func Load(directory string) ([]*picker.Session, error) {
	metadata, err := loadMetadata(directory)
	if err != nil {
		return nil, err
	}
	if err := inspect(directory, metadata); err != nil {
		return nil, err
	}

	return collectListings(metadata), nil
}

func LoadNewest(directory string, limit int) ([]*picker.Session, int, error) {
	names, err := session.ListStoredNames(directory)
	if err != nil {
		return nil, 0, err
	}

	metadata, err := loadNamedMetadata(directory, names)
	if err != nil {
		return nil, 0, err
	}
	total := len(metadata)
	if limit >= 0 && len(metadata) > limit {
		metadata = metadata[:limit]
	}
	if err := inspect(directory, metadata); err != nil {
		return nil, 0, err
	}

	return collectListings(metadata), total, nil
}

type sessionMetadata struct {
	listing        *picker.Session
	isRunningKnown bool
}

func loadMetadata(directory string) ([]sessionMetadata, error) {
	names, err := session.ListStoredNames(directory)
	if err != nil {
		return nil, err
	}

	return loadNamedMetadata(directory, names)
}

func loadNamedMetadata(directory string, names []string) ([]sessionMetadata, error) {
	return loadNamedMetadataFrom(directory, names, readMetadata(directory, names))
}

func loadNamedMetadataFrom(
	directory string,
	names []string,
	readResults map[string]metadataResult,
) ([]sessionMetadata, error) {
	metadata := make([]sessionMetadata, 0, len(names))

	for _, name := range names {
		result := readResults[name]
		storedMeta := result.metadata
		metaError := result.err
		isRunning := false
		isRunningKnown := false
		if metaError != nil {
			var err error
			isRunning, err = session.IsInUse(directory, name)
			if err != nil {
				return nil, err
			}
			isRunningKnown = true
			if isRunning {
				storedMeta, metaError = store.GetListingMeta(directory, name)
			}
		}
		if metaError != nil {
			return nil, fmt.Errorf("could not read session %s metadata: %w", name, metaError)
		}

		listing, isDescribed := describe(storedMeta)
		if !isDescribed {
			continue
		}
		listing.IsRunning = isRunning

		metadata = append(metadata, sessionMetadata{
			listing:        listing,
			isRunningKnown: isRunningKnown,
		})
	}

	sortNewestMetadataFirst(metadata)
	return metadata, nil
}

func inspect(directory string, metadata []sessionMetadata) error {
	for _, storedMetadata := range metadata {
		if !storedMetadata.isRunningKnown {
			isRunning, err := session.IsInUse(directory, storedMetadata.listing.Name)
			if err != nil {
				return err
			}
			storedMetadata.listing.IsRunning = isRunning
		}
	}

	return nil
}

func collectListings(metadata []sessionMetadata) []*picker.Session {
	sessions := make([]*picker.Session, 0, len(metadata))
	for _, storedMetadata := range metadata {
		sessions = append(sessions, storedMetadata.listing)
	}
	return sessions
}

type listingData struct {
	WorkspaceDir string `json:"workspaceDir"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	IsFast       bool   `json:"fast"`
}

func describe(storedMeta *session.Meta) (*picker.Session, bool) {
	var data listingData
	if len(storedMeta.Data) > 0 && json.Unmarshal(storedMeta.Data, &data) != nil {
		return nil, false
	}

	return &picker.Session{
		Name:         storedMeta.Name,
		WorkspaceDir: data.WorkspaceDir,
		StartedAt:    storedMeta.StartedAt,
		TouchedAt:    storedMeta.TouchedAt,
		Title:        storedMeta.Title,
		Model:        strings.Join(model.BuildDisplayName(data.Model), " "),
		ModelID:      data.Model,
		Effort:       data.Effort,
		IsFast:       data.IsFast,
		MessageCount: storedMeta.Messages,
	}, true
}

func sortNewestFirst(sessions []*picker.Session) {
	slices.SortFunc(sessions, compareNewest)
}

func sortNewestMetadataFirst(metadata []sessionMetadata) {
	slices.SortFunc(metadata, func(first, second sessionMetadata) int {
		return compareNewest(first.listing, second.listing)
	})
}

func compareNewest(first *picker.Session, second *picker.Session) int {
	if order := second.TouchedAt.Compare(first.TouchedAt); order != 0 {
		return order
	}
	return strings.Compare(second.Name, first.Name)
}
