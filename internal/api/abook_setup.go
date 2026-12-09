package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/jeeftor/nzb-scout/internal/abook"
	"github.com/jeeftor/nzb-scout/internal/domain"
)

func (h searchHandlers) testAbookAccount(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Identification string `json:"identification"`
		Password       string `json:"password"`
	}
	if err := decodeJSON(w, r, &input, false); err != nil {
		h.failure(w, err)
		return
	}
	input.Identification = strings.TrimSpace(input.Identification)
	if input.Identification == "" || !validInput(input.Identification, 320) || input.Password == "" || !validInput(input.Password, 1024) {
		h.failure(w, invalidQuery("Enter your abook.link username or email and password."))
		return
	}
	boards, err := abook.ForumBoards(r.Context(), input.Identification, input.Password)
	if err == nil {
		writeJSON(w, http.StatusOK, struct {
			Boards []abook.ForumBoard `json:"boards"`
		}{boards})
		return
	}
	var upstream *abook.Error
	if errors.As(err, &upstream) {
		switch upstream.Status {
		case http.StatusUnauthorized:
			writeProblem(w, http.StatusUnauthorized, &domain.Problem{
				Code: "abook_account_unauthorized", Message: "abook.link could not sign in with those credentials.",
			})
			return
		case http.StatusForbidden:
			writeProblem(w, http.StatusForbidden, &domain.Problem{
				Code: "abook_account_forbidden", Message: "This forum account could not access the abook.link board list.",
			})
			return
		case http.StatusTooManyRequests:
			message := "abook.link is rate limiting requests. Try again shortly."
			if upstream.RetryAfter > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(upstream.RetryAfter))
				message = fmt.Sprintf("abook.link is rate limiting requests. Try again in %d seconds.", upstream.RetryAfter)
			}
			writeProblem(w, http.StatusTooManyRequests, &domain.Problem{Code: "abook_rate_limited", Message: message})
			return
		}
	}
	writeProblem(w, http.StatusBadGateway, &domain.Problem{
		Code: "abook_account_unavailable", Message: "Could not check the abook.link forum account. Try again later.",
	})
}
