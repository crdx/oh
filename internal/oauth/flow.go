package oauth

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"crdx.org/oh/internal/auth"
	"crdx.org/oh/internal/req"
)

const chill = 5 * time.Minute

type Slot[C comparable] struct {
	Provider     string
	Field        func(*auth.Credentials) **C
	IsStale      func(*C) bool
	RefreshToken func(*C) string
	Refresh      func(*req.Client, string) (*C, error)
	Inherit      func(child *C, parent *C)
}

func Refresh[C comparable](path string, requests *req.Client, slot Slot[C]) (*C, error) {
	var currentCredentials *C

	err := auth.Update(path, func(storedCredentials *auth.Credentials) error {
		currentCredentials = *slot.Field(storedCredentials)
		if currentCredentials == nil {
			return fmt.Errorf(auth.NotLoggedIn, slot.Provider)
		}
		if !slot.IsStale(currentCredentials) {
			return nil
		}
		if slot.RefreshToken(currentCredentials) == "" {
			return errors.New(auth.LoginExpired)
		}

		attemptedCredentials := *currentCredentials
		refreshedCredentials, err := slot.Refresh(requests, slot.RefreshToken(currentCredentials))
		if err != nil && req.IsRejected(err) {
			latestStoredCredentials, latestCredentials := refreshedElsewhere(path, slot, attemptedCredentials)
			if latestCredentials == nil {
				return fmt.Errorf("%s: %w", auth.LoginRefused, err)
			}

			*storedCredentials = *latestStoredCredentials
			currentCredentials = latestCredentials
			return nil
		}
		if err != nil {
			return fmt.Errorf("%s: %w", auth.LoginRefresh, err)
		}

		slot.Inherit(refreshedCredentials, currentCredentials)
		*slot.Field(storedCredentials) = refreshedCredentials
		currentCredentials = refreshedCredentials
		return nil
	})
	if err != nil {
		return nil, err
	}

	return currentCredentials, nil
}

func refreshedElsewhere[C comparable](path string, slot Slot[C], attemptedCredentials C) (*auth.Credentials, *C) {
	latestStoredCredentials, err := auth.Load(path)
	if err != nil {
		return nil, nil
	}

	latestCredentials := *slot.Field(latestStoredCredentials)
	if latestCredentials == nil || *latestCredentials == attemptedCredentials || slot.IsStale(latestCredentials) {
		return nil, nil
	}

	return latestStoredCredentials, latestCredentials
}

func WaitForCode(
	ctx context.Context,
	listener net.Listener,
	path string,
	state string,
	redirects <-chan string,
) (string, error) {
	type transmission struct {
		code string
		err  error
	}

	radio := make(chan transmission, 1)

	server := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			if path != "" && request.URL.Path != path {
				http.Error(writer, "not found", http.StatusNotFound)

				return
			}

			query := request.URL.Query()

			if query.Get("state") != state {
				http.Error(writer, "state did not match", http.StatusBadRequest)
				radio <- transmission{err: errors.New("the callback state did not match")}

				return
			}

			if failure := query.Get("error"); failure != "" {
				http.Error(writer, failure, http.StatusBadRequest)
				radio <- transmission{err: errors.New("authorisation failed: " + failure)}

				return
			}

			if code := query.Get("code"); code != "" {
				_, _ = fmt.Fprintln(writer, "Authorised. You can close this tab.")
				radio <- transmission{code: code}

				return
			}

			http.Error(writer, "no code", http.StatusBadRequest)
			radio <- transmission{err: errors.New("the callback carried no code")}
		}),
	}

	go func() { _ = server.Serve(listener) }()

	defer func() {
		shutdownContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()

		_ = server.Shutdown(shutdownContext)
	}()

	select {
	case transmission := <-radio:
		return transmission.code, transmission.err
	case redirect := <-redirects:
		return CodeFromRedirect(redirect, state)
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(chill):
		return "", errors.New("gave up waiting")
	}
}
