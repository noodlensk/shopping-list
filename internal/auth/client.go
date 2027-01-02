package auth

import (
	"net/url"
	"unicode/utf8"
)

const (
	claudeCallback = "https://claude.ai/api/mcp/auth_callback"
	claudeHost     = "claude.ai"

	// The login of the voice assistant runs on the owner's computer, so the code never leaves it.
	deviceClientID = "voice-assistant"
	deviceCallback = "http://127.0.0.1:8976/callback"
)

// client is a program that may ask for access.
type client struct {
	Name        string
	Destination string
	callback    string
}

var (
	claude = client{Name: "Claude", Destination: claudeHost, callback: claudeCallback}
	device = client{Name: "The voice assistant", Destination: "your speakers", callback: deviceCallback}
)

// findClient knows the voice assistant and client documents hosted by Claude. The document is not
// fetched: all it could tell us is the return address, and only one is allowed here anyway.
func findClient(id string) (client, bool) {
	if id == deviceClientID {
		return device, true
	}

	u, err := url.Parse(id)

	return claude, err == nil && len(id) <= maxField && utf8.ValidString(id) && u.Scheme == "https" && u.Host == claudeHost &&
		u.User == nil && u.Fragment == "" && len(u.Path) > 1
}
