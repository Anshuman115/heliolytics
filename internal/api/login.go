package api

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/Anshuman115/heliolytics/internal/auth"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/store"
)

const (
	maxLoginBody       int64 = 4 << 10
	maxDeviceNameRunes       = 64
)

type loginHandler struct {
	st     *store.Store
	policy middleware.IPPolicy
	limit  *middleware.Limiter
	// slots bounds the memory that password hashing can use at once.
	slots *middleware.Semaphore
}

type loginResponse struct {
	Token    string `json:"token"`
	ServerID string `json:"serverId"`
}

func (h *loginHandler) login(w http.ResponseWriter, r *http.Request) {
	const route = "/api/auth/login"
	outcome := middleware.OutcomeFrom(r)
	if !h.policy.Admit(w, r, h.limit) {
		return
	}
	body, failure := middleware.ReadBody(w, r, maxLoginBody)
	if failure != nil {
		outcome.Reject(w, middleware.ReasonBodyInvalid, failure)
		return
	}
	password, device, client, failure := parseLogin(body)
	if failure != nil {
		outcome.Reject(w, middleware.ReasonBodyInvalid, failure)
		return
	}

	server, err := h.st.ServerLogin(r.Context())
	if err != nil {
		writeStoreFailure(w, route, err, "")
		return
	}
	if server.PasswordHash == "" {
		middleware.WriteCode(w, http.StatusServiceUnavailable, middleware.CodeNotSetUp)
		return
	}
	if !h.slots.Acquire() {
		w.Header().Set("Retry-After", "1")
		middleware.WriteCode(w, http.StatusServiceUnavailable, middleware.CodeServerBusy)
		return
	}
	matches, err := auth.CheckPassword(server.PasswordHash, password)
	h.slots.Release()
	if err != nil {
		log.Printf("route=%s: %v", route, err)
		middleware.WriteCode(w, http.StatusInternalServerError, middleware.CodeInternal)
		return
	}
	if !matches {
		outcome.Reject(w, middleware.ReasonWrongPassword,
			middleware.Fail(http.StatusUnauthorized, middleware.CodeWrongPassword))
		return
	}

	token, hash := auth.NewToken()
	if err := h.st.AddDevice(r.Context(), device, client, hash); err != nil {
		writeStoreFailure(w, route, err, "")
		return
	}
	writeJSON(w, http.StatusOK, loginResponse{Token: token, ServerID: server.ServerID})
}

func (h *loginHandler) logout(w http.ResponseWriter, r *http.Request) {
	if _, err := h.st.RemoveDevice(r.Context(), middleware.DeviceFrom(r).ID); err != nil {
		writeStoreFailure(w, "/api/auth/logout", err, "")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func parseLogin(body []byte) (password, device string, client auth.Client, failure *middleware.Error) {
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	fields, failure := strictObject(body)
	if failure != nil {
		return "", "", "", failure
	}
	if len(fields) != 3 ||
		json.Unmarshal(fields["password"], &password) != nil ||
		json.Unmarshal(fields["deviceName"], &device) != nil ||
		json.Unmarshal(fields["client"], &client) != nil {
		return "", "", "", invalid
	}
	device = strings.TrimSpace(device)
	if password == "" || device == "" || utf8.RuneCountInString(device) > maxDeviceNameRunes ||
		strings.ContainsFunc(device, isControl) || !client.Valid() {
		return "", "", "", invalid
	}
	return password, device, client, nil
}

// isControl keeps terminal control bytes out of the device list.
func isControl(r rune) bool { return r < 0x20 || r >= 0x7f && r < 0xa0 }
