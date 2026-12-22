package api

import "net/http"

// apiVersion changes only when an older app can no longer use this server.
const apiVersion = 1

type versionResponse struct {
	Product    string  `json:"product"`
	Version    *string `json:"version"`
	APIVersion int     `json:"apiVersion"`
	Commit     *string `json:"commit"`
	BuiltAt    *string `json:"builtAt"`
}

func (v versionResponse) serve(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, v)
}

func optionalString(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
