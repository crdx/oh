package auth

// The login failures that every provider reports, as in the row "Login expired; log in again". A
// cause can follow, as in "Login refused; log in again: HTTP 400: {"error":"invalid_grant"}".
const (
	NotLoggedIn  = "not logged in to %s; log in first" // with the provider's name, as in "not logged in to Anthropic; log in first"
	LoginExpired = "login expired; log in again"       // when stored credentials can no longer be refreshed
	LoginRefused = "login refused; log in again"       // when the provider refuses a refresh; the cause follows
	LoginRefresh = "login refresh"                     // when a refresh fails for another reason; the cause follows
	saveLogin    = "save login"                        // when the credentials file cannot be written; the cause follows
)
