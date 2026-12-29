package login

import (
	"net/http"

	"golang.org/x/oauth2"
)

func NewGitHubForTest(e oauth2.Endpoint, api string) Provider {
	return &github{oauth2.Config{ClientID: "x", ClientSecret: "x", Endpoint: e}, http.DefaultClient, api}
}
