package sab

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// ServerInfo describes an NNTP server without its credentials.
type ServerInfo struct {
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	TLS         bool   `json:"tls"`
	Connections int    `json:"connections"`
}

// Servers discovers NNTP connection details from the configured SABnzbd API.
func (c *Client) Servers(ctx context.Context) ([]ServerInfo, error) {
	answer, err := c.get(ctx, url.Values{"mode": {"get_config"}, "section": {"servers"}})
	if err != nil {
		// An upstream config error can echo values besides the API key.
		var failure *Error
		if errors.As(err, &failure) && failure.Code == CodeRejected {
			return nil, &Error{Code: CodeRejected, Message: "SABnzbd refused to share server settings. Check that its API access allows configuration reads."}
		}
		return nil, err
	}
	var config *struct {
		Servers []struct {
			Name        string          `json:"name"`
			Host        string          `json:"host"`
			Port        json.Number     `json:"port"`
			SSL         json.RawMessage `json:"ssl"`
			Connections json.Number     `json:"connections"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(answer.Config, &config); err != nil || config == nil {
		return nil, invalidResponse()
	}
	servers := make([]ServerInfo, 0, len(config.Servers))
	for _, entry := range config.Servers {
		port, portErr := entry.Port.Int64()
		connections, connectionsErr := entry.Connections.Int64()
		ssl := strings.Trim(string(entry.SSL), `"`)
		tls, tlsErr := strconv.ParseBool(ssl)
		name, host := strings.TrimSpace(entry.Name), strings.TrimSpace(entry.Host)
		// SABnzbd allows zero ports and connection counts in saved entries.
		// Only suggest entries that can be used as NNTP connection details.
		if name == "" || host == "" || strings.ContainsAny(host, "/\\@?#") ||
			portErr != nil || port < 1 || port > 65535 ||
			connectionsErr != nil || connections < 1 || connections > 500 || tlsErr != nil {
			continue
		}
		servers = append(servers, ServerInfo{Name: name, Host: host, Port: int(port), TLS: tls, Connections: int(connections)})
	}
	return servers, nil
}
