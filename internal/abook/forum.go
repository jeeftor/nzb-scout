package abook

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// ForumBoard contains the fields Scout can use as catalogue board choices.
type ForumBoard struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type forumBoard struct {
	ForumBoard
	Children []ForumBoard `json:"children"`
}

// ForumBoards signs in for a single board lookup. Credentials and the session
// token remain local to the request.
func ForumBoards(ctx context.Context, identification, password string) ([]ForumBoard, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return forumBoards(ctx, newHTTPClient(), identification, password)
}

func forumBoards(ctx context.Context, client *http.Client, identification, password string) ([]ForumBoard, error) {
	credentials, err := json.Marshal(struct {
		Identification string `json:"identification"`
		Password       string `json:"password"`
	}{identification, password})
	if err != nil {
		return nil, &Error{Status: http.StatusBadGateway}
	}
	login, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/token", bytes.NewReader(credentials))
	if err != nil {
		return nil, &Error{Status: http.StatusBadGateway}
	}
	login.Header.Set("Content-Type", "application/json")
	var session struct {
		Token string `json:"token"`
	}
	if err := requestJSON(client, login, &session); err != nil {
		return nil, err
	}
	if session.Token == "" || len(session.Token) > 512 || strings.ContainsAny(session.Token, "\r\n\t ") {
		return nil, &Error{Status: http.StatusBadGateway}
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/api/abook/boards", nil)
	if err != nil {
		return nil, &Error{Status: http.StatusBadGateway}
	}
	request.Header.Set("Authorization", "Token "+session.Token)
	var index struct {
		Categories []struct {
			Boards []forumBoard `json:"boards"`
		} `json:"categories"`
	}
	if err := requestJSON(client, request, &index); err != nil {
		return nil, err
	}
	if index.Categories == nil {
		return nil, &Error{Status: http.StatusBadGateway}
	}

	choices := []ForumBoard{}
	seen := make(map[string]bool)
	add := func(board ForumBoard) {
		if board.Name == "" || board.Slug == "" || seen[board.Slug] {
			return
		}
		seen[board.Slug] = true
		choices = append(choices, board)
	}
	for _, category := range index.Categories {
		for _, board := range category.Boards {
			add(board.ForumBoard)
			for _, child := range board.Children {
				add(child)
			}
		}
	}
	return choices, nil
}
