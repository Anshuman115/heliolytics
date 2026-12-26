package middleware

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/Anshuman115/heliolytics/internal/ai"
)

const (
	CodeInvalidDate        = "invalid_date"
	CodeInvalidRange       = "invalid_range"
	CodeInvalidMetric      = "invalid_metric"
	CodeInvalidParameter   = "invalid_parameter"
	CodeRangeTooLarge      = "range_too_large"
	CodeInvalidBody        = "invalid_body"
	CodeUnknownPart        = "unknown_part"
	CodeEmptyUpload        = "empty_upload"
	CodeInvalidProxyHeader = "invalid_proxy_header"
	CodeInvalidSession     = "invalid_session"
	CodeInvalidCatalog     = "invalid_catalog"
	CodeInvalidType        = "invalid_type"
	CodeInvalidProfile     = "invalid_profile"
	CodeGoalOutOfRange     = "goal_out_of_range"
	CodeInvalidSleepPlan   = "invalid_sleep_plan"
	CodeActivityNotAuto    = "activity_not_auto"
	CodeSessionConflict    = "session_conflict"
	CodePayloadTooLarge    = "payload_too_large"
	CodeUnauthorized       = "unauthorized"
	CodeForbidden          = "forbidden"
	CodeWrongPassword      = "wrong_password"
	CodeNotSetUp           = "not_set_up"
	CodeRateLimited        = "rate_limited"
	CodeNotFound           = "not_found"
	CodeRestoreExpired     = "restore_expired"
	CodeMethodNotAllowed   = "method_not_allowed"
	CodeServerBusy         = "server_busy"
	CodeRequestTimeout     = "request_timeout"
	CodeInternal           = "internal"

	CodeAIOff        = "ai_off"
	CodeAINotSetUp   = "ai_not_set_up"
	CodeAIBusy       = "ai_busy"
	CodeAIDailyLimit = "ai_daily_limit"
	CodeAIBadAddress = "ai_bad_address"
)

// errorMessages holds the only client-visible text for each code. Nothing
// derived from the request, the database or a panic belongs here.
var errorMessages = map[string]string{
	CodeInvalidDate:        "from and to must be YYYY-MM-DD and must appear together",
	CodeInvalidRange:       "from must not be after to",
	CodeInvalidMetric:      "unknown or repeated metric",
	CodeInvalidParameter:   "a query parameter is not valid",
	CodeRangeTooLarge:      "the requested range is too large",
	CodeInvalidBody:        "the request body is not valid",
	CodeUnknownPart:        "an unknown part was submitted",
	CodeEmptyUpload:        "no non-empty band data part was submitted",
	CodeInvalidProxyHeader: "the proxy header is not valid",
	CodeInvalidSession:     "the session metadata is not valid",
	CodeInvalidCatalog:     "the catalog is not valid",
	CodeInvalidType:        "a submitted band type is not valid",
	CodeInvalidProfile:     "the profile is not valid",
	CodeGoalOutOfRange:     "every goal must match its allowed range and step",
	CodeInvalidSleepPlan:   "the sleep plan is not valid",
	CodeActivityNotAuto:    "only an auto activity can be kept as a workout",
	CodeSessionConflict:    "the session was already stored with different content",
	CodePayloadTooLarge:    "the request body is too large",
	CodeUnauthorized:       "sign in again",
	CodeForbidden:          "this sign-in is not allowed to do this",
	CodeWrongPassword:      "the password is wrong",
	CodeNotSetUp:           "no password is set on this server yet",
	CodeRateLimited:        "too many requests",
	CodeNotFound:           "no such route",
	CodeRestoreExpired:     "the restore window has passed",
	CodeMethodNotAllowed:   "method not allowed for this route",
	CodeServerBusy:         "the server is busy",
	CodeRequestTimeout:     "the request timed out",
	CodeInternal:           "internal error",

	CodeAIOff:        "AI is turned off",
	CodeAINotSetUp:   "no AI model is set up",
	CodeAIBusy:       "an answer cannot start in this chat now",
	CodeAIDailyLimit: "the limit of answers for today is reached",
	CodeAIBadAddress: "the address of the AI service is not valid",

	ai.CodeUnreachable:  "the AI service cannot be reached",
	ai.CodeKeyRejected:  "the AI service refused the key",
	ai.CodeNoModel:      "the AI service does not know this model",
	ai.CodeNoTools:      "this model cannot use tools",
	ai.CodeRateLimited:  "the AI service has reached a usage limit",
	ai.CodeNoCredit:     "the account at the AI service has no credit",
	ai.CodeTimeout:      "the AI service took too long",
	ai.CodeSignInNeeded: "sign in to ChatGPT",
	ai.CodeInterrupted:  "the answer was interrupted",
	ai.CodeFailed:       "the AI service did not answer properly",
}

type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return errorMessages[e.Code]
}

func Fail(status int, code string) *Error { return &Error{Status: status, Code: code} }

type errorEnvelope struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func WriteCode(w http.ResponseWriter, status int, code string) {
	WriteError(w, &Error{Status: status, Code: code})
}

func WriteError(w http.ResponseWriter, e *Error) {
	body, _ := json.Marshal(errorEnvelope{Error: errorBody{Code: e.Code, Message: e.Error()}})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(e.Status)
	_, _ = w.Write(append(body, '\n'))
}

func WriteRetryAfter(w http.ResponseWriter, seconds int) {
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	WriteCode(w, http.StatusTooManyRequests, CodeRateLimited)
}

func HeaderWritten(w http.ResponseWriter) bool {
	for {
		if state, ok := w.(interface{ HeaderWritten() bool }); ok {
			return state.HeaderWritten()
		}
		unwrapper, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return false
		}
		w = unwrapper.Unwrap()
	}
}
