package domain

import "fmt"

// EngineFailure classifies an adapter or NZB failure without exposing upstream data.
type EngineFailure struct {
	Code       string
	HTTPStatus int
	Cause      error
}

func (e *EngineFailure) Error() string {
	switch e.Code {
	case "timeout":
		return "The search engine did not respond before the timeout."
	case "transport_error":
		return "Could not connect to or read from the search engine."
	case "redirect":
		return fmt.Sprintf("The search engine redirected the request (HTTP %d).", e.HTTPStatus)
	case "http_status":
		return fmt.Sprintf("The search engine returned HTTP %d.", e.HTTPStatus)
	case "unrecognized_page":
		return "The search engine returned a page nzb-scout could not recognize."
	case "invalid_response":
		return "The search engine returned an invalid response."
	case "authentication_failed":
		return "The search engine could not sign in with the configured credentials."
	case "authentication_unavailable":
		return "The search engine sign-in service is unavailable."
	case "response_too_large":
		return "The search engine response exceeded the size limit."
	case "nzb_invalid":
		return "The downloaded data could not be read as a usable NZB."
	case "nzb_wrong_group":
		return "The NZB contains files outside the selected newsgroups."
	case "nzb_storage":
		return "The NZB could not be read or saved in local storage."
	case "nzb_fetch_failed":
		return "The result did not provide a usable NZB."
	case "direct_index_empty":
		return "Import saved headers for a selected group from Headers to use Direct search."
	case "direct_index_read":
		return "Could not read the local header index."
	case "direct_index_limit":
		return "Search too broad. Paste the full Usenet header or enter a more specific term."
	case "engine_unavailable":
		return "The engine that provided this result is unavailable."
	case "cancelled":
		return "The request was cancelled."
	default:
		return "The search engine could not complete the request."
	}
}

// Unwrap exposes cancellation and timeout causes to callers.
func (e *EngineFailure) Unwrap() error { return e.Cause }
