package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/middleware"
	"github.com/Anshuman115/heliolytics/internal/parse"
	"github.com/Anshuman115/heliolytics/internal/store"
)

// maxIngestParts counts session and catalog.
const maxIngestParts = 40

// largePartName is the only part that may use the large caps, and only in an
// upload of exactly session, catalog and this part.
const (
	largePartName  = "0x07_raw.bin"
	largeShapeSize = 3
)

// maxIngestTime bounds one save, which may outlive its request.
const maxIngestTime = 15 * time.Minute

type ingestHandler struct {
	run IngestFunc
}

type ingestPayload struct {
	session sessionFields
	catalog []byte
	blobs   map[string][]byte
}

type sessionFields struct {
	sessionID string
	startedAt string
	endedAt   string
	deviceMAC string
	battery   *json.Number
}

// envelope collects the parts of one upload.
type envelope struct {
	// large is set when the body is above the normal cap; the shape must then
	// be eligible for the large caps.
	large       bool
	parts       int
	session     []byte
	catalog     []byte
	haveSession bool
	haveCatalog bool
	blobs       map[string][]byte
}

// prepare rejects structural envelope errors.
func (h *ingestHandler) prepare(r *http.Request, body []byte) (any, error) {
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	// The body is already bounded by the route guard at the large cap. Above the
	// normal cap it is accepted only when its shape is eligible.
	env := envelope{
		large: int64(len(body)) > maxIngestBody,
		blobs: make(map[string][]byte, len(health.ParsedTypes)),
	}
	for {
		part, err := reader.NextRawPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if env.large {
				// Framing that cannot be walked cannot show the eligible shape.
				return nil, middleware.Fail(http.StatusRequestEntityTooLarge, middleware.CodePayloadTooLarge)
			}
			return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
		}
		if failure := env.readPart(part); failure != nil {
			return nil, failure
		}
	}
	if !env.haveSession || !env.haveCatalog {
		return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	if !hasNonEmptyBlob(env.blobs) {
		return nil, middleware.Fail(http.StatusBadRequest, middleware.CodeEmptyUpload)
	}

	fields, failure := strictObject(env.session)
	if failure != nil {
		return nil, failure
	}
	session, failure := sessionFieldsOf(fields)
	if failure != nil {
		return nil, failure
	}
	return &ingestPayload{session: session, catalog: env.catalog, blobs: env.blobs}, nil
}

// readPart checks one part against the envelope rules and stores its bytes.
func (e *envelope) readPart(part *multipart.Part) *middleware.Error {
	e.parts++
	if e.parts > maxIngestParts {
		return middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	if encoding := part.Header.Get("Content-Transfer-Encoding"); encoding != "" &&
		!strings.EqualFold(encoding, "identity") {
		return middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	if mediaType := part.Header.Get("Content-Type"); strings.HasPrefix(
		strings.ToLower(strings.TrimSpace(mediaType)), "multipart/") {
		return middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	name := part.FormName()
	if name == "" {
		return middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	limit := maxIngestBody
	if e.large {
		if e.parts > largeShapeSize || (name != "session" && name != "catalog" && name != largePartName) {
			return middleware.Fail(http.StatusRequestEntityTooLarge, middleware.CodePayloadTooLarge)
		}
		if name == largePartName {
			limit = maxIngestLargeBody
		}
	}
	data, err := io.ReadAll(io.LimitReader(part, limit+1))
	if err != nil {
		return middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	}
	if int64(len(data)) > limit {
		return middleware.Fail(http.StatusRequestEntityTooLarge, middleware.CodePayloadTooLarge)
	}
	switch name {
	case "session":
		if e.haveSession {
			return middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
		}
		e.haveSession = true
		e.session = data
	case "catalog":
		if e.haveCatalog {
			return middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
		}
		e.haveCatalog = true
		e.catalog = data
	default:
		code, ok := rawTypeCode(name)
		if !ok {
			return middleware.Fail(http.StatusBadRequest, middleware.CodeUnknownPart)
		}
		if _, duplicate := e.blobs[code]; duplicate {
			return middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
		}
		e.blobs[code] = data
	}
	return nil
}

func (h *ingestHandler) serve(w http.ResponseWriter, r *http.Request) {
	payload := middleware.Payload(r).(*ingestPayload)
	meta, failure := payload.session.meta()
	if failure != nil {
		middleware.WriteError(w, failure)
		return
	}
	result, err := h.save(r.Context(), meta, payload)
	if err != nil {
		writeIngestError(w, err)
		return
	}
	normalizeIngestResult(&result)
	writeJSON(w, http.StatusOK, result)
}

// save runs the upload to its end even when the request ends first. A first
// upload can outlast one request on a slow server; the phone resends the same
// upload and then gets the stored result.
func (h *ingestHandler) save(reqCtx context.Context, meta store.SessionMeta, payload *ingestPayload) (ingest.Result, error) {
	type outcome struct {
		result ingest.Result
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(reqCtx), maxIngestTime)
		defer cancel()
		var out outcome
		defer func() {
			if value := recover(); value != nil {
				out.err = fmt.Errorf("panic: %v\n%s", value, debug.Stack())
			}
			if reqCtx.Err() != nil {
				log.Printf("upload finished after its request ended: err=%v", out.err)
			}
			done <- out
		}()
		out.result, out.err = h.run(ctx, meta, payload.catalog, payload.blobs)
	}()
	select {
	case out := <-done:
		return out.result, out.err
	case <-reqCtx.Done():
		return ingest.Result{}, reqCtx.Err()
	}
}

func (f sessionFields) meta() (store.SessionMeta, *middleware.Error) {
	invalid := middleware.Fail(http.StatusUnprocessableEntity, middleware.CodeInvalidSession)
	startedAt, err := time.Parse(time.RFC3339, f.startedAt)
	if err != nil {
		return store.SessionMeta{}, invalid
	}
	endedAt, err := time.Parse(time.RFC3339, f.endedAt)
	if err != nil {
		return store.SessionMeta{}, invalid
	}
	var battery *int
	if f.battery != nil {
		value, ok := boundedInt(*f.battery, 0, 100)
		if !ok {
			return store.SessionMeta{}, invalid
		}
		battery = &value
	}
	meta := store.SessionMeta{
		ID:         f.sessionID,
		DeviceMAC:  f.deviceMAC,
		StartedAt:  startedAt,
		EndedAt:    endedAt,
		BatteryPct: battery,
	}
	if meta.Validate() != nil {
		return store.SessionMeta{}, invalid
	}
	return meta, nil
}

// rawTypeCode maps a part name to its key. Identity comes from the part name,
// never from the filename. Every well-formed key is accepted; parsers decide
// separately whether the bytes are decoded.
func rawTypeCode(name string) (string, bool) {
	code, ok := strings.CutSuffix(name, "_raw.bin")
	if !ok || !health.PartKeyPattern.MatchString(code) {
		return "", false
	}
	return code, true
}

func hasNonEmptyBlob(blobs map[string][]byte) bool {
	for _, data := range blobs {
		if len(data) > 0 {
			return true
		}
	}
	return false
}

func sessionFieldsOf(fields map[string]json.RawMessage) (sessionFields, *middleware.Error) {
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	var out sessionFields
	targets := map[string]*string{
		"sessionId": &out.sessionID,
		"startedAt": &out.startedAt,
		"endedAt":   &out.endedAt,
		"deviceMac": &out.deviceMAC,
	}
	for name, target := range targets {
		raw, ok := fields[name]
		if !ok {
			return sessionFields{}, invalid
		}
		value, ok := decodeString(raw)
		if !ok {
			return sessionFields{}, invalid
		}
		*target = value
	}
	if raw, ok := fields["batteryPercent"]; ok {
		number, ok := decodeNullableNumber(raw)
		if !ok {
			return sessionFields{}, invalid
		}
		out.battery = number
	}
	for name := range fields {
		if _, required := targets[name]; required || name == "batteryPercent" {
			continue
		}
		return sessionFields{}, invalid
	}
	return out, nil
}

func writeIngestError(w http.ResponseWriter, err error) {
	var parseErr *parse.ParseError
	switch {
	case errors.As(err, &parseErr):
		middleware.WriteError(w, parseFailure(parseErr))
	case errors.Is(err, store.ErrSessionConflict):
		middleware.WriteCode(w, http.StatusConflict, middleware.CodeSessionConflict)
	default:
		writeStoreFailure(w, "ingest", err, middleware.CodeInvalidSession)
	}
}

func parseFailure(parseErr *parse.ParseError) *middleware.Error {
	code := middleware.CodeInvalidType
	switch parseErr.Code {
	case parse.ErrCodeInvalidCatalog:
		code = middleware.CodeInvalidCatalog
	case parse.ErrCodeInvalidWindow:
		code = middleware.CodeInvalidSession
	}
	failure := middleware.Fail(http.StatusUnprocessableEntity, code)
	if parseErr.TypeCode != "" {
		failure.Message = failure.Error() + " for band type " + parseErr.TypeCode
	}
	return failure
}

func normalizeIngestResult(result *ingest.Result) {
	if result.Types == nil {
		result.Types = make(map[string]ingest.TypeResult)
	}
	for code, value := range result.Types {
		if value.Warnings == nil {
			value.Warnings = []string{}
			result.Types[code] = value
		}
	}
	if result.Warnings == nil {
		result.Warnings = []string{}
	}
}

func strictObject(body []byte) (map[string]json.RawMessage, *middleware.Error) {
	invalid := middleware.Fail(http.StatusBadRequest, middleware.CodeInvalidBody)
	decoder := json.NewDecoder(bytes.NewReader(body))
	token, err := decoder.Token()
	if err != nil {
		return nil, invalid
	}
	if open, ok := token.(json.Delim); !ok || open != '{' {
		return nil, invalid
	}
	out := make(map[string]json.RawMessage)
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, invalid
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil, invalid
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil {
			return nil, invalid
		}
		if _, duplicate := out[key]; duplicate {
			return nil, invalid
		}
		out[key] = raw
	}
	if _, err := decoder.Token(); err != nil {
		return nil, invalid
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, invalid
	}
	return out, nil
}

func decodeString(raw json.RawMessage) (string, bool) {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false
	}
	return value, true
}

func decodeNullableString(raw json.RawMessage) (*string, bool) {
	trimmed := bytes.TrimSpace(raw)
	if string(trimmed) == "null" {
		return nil, true
	}
	value, ok := decodeString(trimmed)
	if !ok {
		return nil, false
	}
	return &value, true
}

func decodeNullableNumber(raw json.RawMessage) (*json.Number, bool) {
	trimmed := bytes.TrimSpace(raw)
	if string(trimmed) == "null" {
		return nil, true
	}
	if len(trimmed) == 0 {
		return nil, false
	}
	if first := trimmed[0]; (first < '0' || first > '9') && first != '-' {
		return nil, false
	}
	var number json.Number
	if err := json.Unmarshal(trimmed, &number); err != nil {
		return nil, false
	}
	return &number, true
}
