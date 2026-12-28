package backend

import (
	"crdx.org/oh/pkg/provider/codex"

	"crdx.org/oh/internal/app/model"
)

func connectCodex(choice model.Choice, selection model.Selection, endpoint string) (*Connection, error) {
	tokens, address := resolveCodexCredentials(endpoint)

	client, err := codex.New(tokens, choice.ID, selection.Effort)
	if err != nil {
		return nil, err
	}
	client.URL = address
	client.IsFast = selection.IsFast

	return &Connection{Client: client, ToolsText: codex.FormatTools, Search: newSearchClient(tokens, address)}, nil
}

func resolveCodexCredentials(endpoint string) (codex.TokenSource, string) {
	if endpoint != "" {
		return codex.BuildStatic(standInToken, standInToken), endpoint
	}

	return codex.OpenStoredCredentials(), codex.Endpoint
}

func newSearchClient(tokens codex.TokenSource, address string) *codex.SearchClient {
	search := codex.NewSearch(tokens)
	search.URL = address

	return search
}
