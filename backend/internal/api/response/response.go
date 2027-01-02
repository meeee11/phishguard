package response

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"phishguard/internal/csvutil"
	"phishguard/internal/doctime"
	"phishguard/internal/logutil"
	"phishguard/internal/util"
	"phishguard/pkg/apperr"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
)

const (
	jsonContentType    = "application/json; charset=utf-8"
	ProblemContentType = "application/problem+json"
	jsonBufInitCap     = 4096
	jsonBufMaxCap      = 256 << 10
)

type jsonEncodeBuf struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var jsonBufPool = sync.Pool{New: func() any {
	eb := &jsonEncodeBuf{}
	eb.buf.Grow(jsonBufInitCap)
	eb.enc = json.NewEncoder(&eb.buf)
	eb.enc.SetEscapeHTML(false)
	return eb
}}

func getJSONBuf() *jsonEncodeBuf {
	eb := jsonBufPool.Get().(*jsonEncodeBuf)
	eb.buf.Reset()
	return eb
}

func putJSONBuf(eb *jsonEncodeBuf) {
	if eb.buf.Cap() <= jsonBufMaxCap {
		jsonBufPool.Put(eb)
	}
}

func writeBytes(w http.ResponseWriter, status int, contentType string, body []byte) {
	if status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	hdr := w.Header()
	hdr.Set("Content-Type", contentType)
	if hdr.Get("Cache-Control") == "" {
		hdr.Set("Cache-Control", "no-store")
	}
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		logutil.Errorf("write response body: %v", err)
	}
}

func WriteJSON(w http.ResponseWriter, status int, value any) {
	writeJSONWithCT(w, status, value, jsonContentType)
}

func WriteRawJSON(w http.ResponseWriter, status int, body []byte) {
	writeBytes(w, status, jsonContentType, body)
}

func writeJSONWithCT(w http.ResponseWriter, status int, value any, contentType string) {
	if status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	eb := getJSONBuf()
	defer putJSONBuf(eb)
	if err := eb.enc.Encode(value); err != nil {
		logutil.Errorf("encode response: %v", err)
		writeBytes(w, http.StatusInternalServerError, jsonContentType, []byte(`{"code":"INTERNAL_ERROR","key":"error.internal"}`))
		return
	}
	body := bytes.TrimSuffix(eb.buf.Bytes(), []byte{'\n'})
	writeBytes(w, status, contentType, body)
}

type ErrorResponse struct {
	Type      string              `json:"type"`
	Title     string              `json:"title"`
	Status    int                 `json:"status"`
	Detail    string              `json:"detail"`
	RequestID string              `json:"request_id,omitempty"`
	Code      apperr.ErrorCode    `json:"code"`
	Key       string              `json:"key,omitempty"`
	Params    map[string]any      `json:"params,omitempty"`
	Fields    map[string][]string `json:"fields,omitempty"`
}

func problemType(key string, code apperr.ErrorCode) string {
	slug := key
	if slug == "" {
		slug = string(code)
	}
	return "urn:phishguard:problem:" + strings.NewReplacer("_", "-", ".", "-").Replace(strings.ToLower(slug))
}

func NewEnvelope(w http.ResponseWriter, status int, code apperr.ErrorCode, key, detail string) ErrorResponse {
	return ErrorResponse{
		Type: problemType(key, code), Title: http.StatusText(status), Status: status, Detail: detail,
		RequestID: w.Header().Get("X-Request-ID"), Code: code, Key: key,
	}
}

func writeStdProblem(w http.ResponseWriter, r *http.Request, status int, code apperr.ErrorCode, key string) {
	writeJSONWithCT(w, status, NewEnvelope(w, status, code, key, i18n.T(r.Context(), key)), ProblemContentType)
}

func WriteAppError(w http.ResponseWriter, r *http.Request, err error) {
	var ae *apperr.AppError
	if err == nil || !errors.As(err, &ae) || ae == nil {
		logutil.Errorf("unexpected error %s %s: %v", r.Method, r.URL.Path, err)
		writeStdProblem(w, r, http.StatusInternalServerError, apperr.ErrInternal, "error.internal")
		return
	}
	switch ae.Code {
	case apperr.ErrInternal:
		logutil.Errorf("internal error %s %s: %s", r.Method, r.URL.Path, ae.Error())
	case apperr.ErrValidation, apperr.ErrNotFound:
		logutil.Debugf("client error %s %s: %s", r.Method, r.URL.Path, ae.Error())
	default:
		logutil.Warnf("client error %s %s: %s", r.Method, r.URL.Path, ae.Error())
	}
	status := ae.StatusCode()
	env := NewEnvelope(w, status, ae.Code, string(ae.Key()), ae.ClientMessage(r.Context()))
	env.Params = ae.Params()
	writeJSONWithCT(w, status, env, ProblemContentType)
}

type ProblemExtender interface{ ProblemStatus() int }

func WriteProblemExtended(w http.ResponseWriter, value ProblemExtender) {
	status := value.ProblemStatus()
	if status < 400 || status > 599 {
		logutil.Errorf("problem document with non-error status %d; coercing to 500", status)
		status = http.StatusInternalServerError
	}
	writeJSONWithCT(w, status, value, ProblemContentType)
}

func WriteValidationErrors(w http.ResponseWriter, r *http.Request, fields map[string][]string) {
	env := NewEnvelope(w, http.StatusUnprocessableEntity, apperr.ErrValidation, "error.validation", i18n.T(r.Context(), "error.validation"))
	env.Fields = fields
	writeJSONWithCT(w, http.StatusUnprocessableEntity, env, ProblemContentType)
}

func WriteUnauthorized(w http.ResponseWriter, r *http.Request) {
	writeStdProblem(w, r, http.StatusUnauthorized, apperr.ErrUnauthorized, "error.unauthorized")
}
func WriteInternalError(w http.ResponseWriter, r *http.Request) {
	writeStdProblem(w, r, http.StatusInternalServerError, apperr.ErrInternal, "error.internal")
}
func WriteMethodNotAllowed(w http.ResponseWriter, r *http.Request) {
	writeStdProblem(w, r, http.StatusMethodNotAllowed, apperr.ErrMethodNotAllowed, "error.method_not_allowed")
}
func WriteForbidden(w http.ResponseWriter, r *http.Request) {
	WriteAppError(w, r, apperr.NewForbiddenKey(msg.M("error.cross_origin", nil)))
}

func TruncateRunes(s string, max int) string {
	if runes := []rune(s); len(runes) > max {
		return string(runes[:max])
	}
	return s
}

func AttachmentFilename(name string) string {
	escaped := url.PathEscape(name)
	if name == escaped {
		return fmt.Sprintf(`attachment; filename="%s"`, name)
	}
	fallback := make([]rune, 0, len(name))
	for _, r := range name {
		if r >= 0x20 && r <= 0x7e && r != '"' && r != '\\' {
			fallback = append(fallback, r)
		}
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, string(fallback), escaped)
}

func ExportCSV(w http.ResponseWriter, filename string, headers []string, rows func(write func(...string)) error) {
	hdr := w.Header()
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Content-Type-Options", "nosniff")
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
	eb := getJSONBuf()
	defer putJSONBuf(eb)
	buf := &eb.buf
	type csvWriteAbort struct{}
	var (
		writeErr   error
		flushedAny bool
	)
	flushBuf := func() {
		if writeErr == nil && buf.Len() > 0 {
			if !flushedAny {
				hdr.Set("Content-Type", "text/csv; charset=utf-8")
				hdr.Set("Content-Disposition", AttachmentFilename(filename))
				flushedAny = true
			}
			if _, err := w.Write(buf.Bytes()); err != nil {
				writeErr = err
			}
			buf.Reset()
		}
	}
	flushCSV := func(fields ...string) {
		if writeErr != nil {
			panic(csvWriteAbort{})
		}
		for i, f := range fields {
			if i > 0 {
				buf.WriteByte(',')
			}
			f = csvutil.SanitizeSpreadsheetCell(f)
			if strings.ContainsAny(f, ",\"\r\n") {
				buf.WriteByte('"')
				buf.WriteString(strings.ReplaceAll(f, `"`, `""`))
				buf.WriteByte('"')
			} else {
				buf.WriteString(f)
			}
		}
		buf.WriteString("\r\n")
		if buf.Len() >= 4096 {
			flushBuf()
			if writeErr != nil {
				panic(csvWriteAbort{})
			}
		}
	}
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	var rowsErr error
	func() {
		defer func() {
			if rv := recover(); rv != nil {
				if _, ok := rv.(csvWriteAbort); !ok {
					panic(rv)
				}
			}
		}()
		flushCSV(headers...)
		rowsErr = rows(flushCSV)
	}()
	if rowsErr != nil && !flushedAny && writeErr == nil {
		logutil.Errorf("generate CSV export %s failed before first flush: %v", filename, rowsErr)
		hdr.Del("Content-Disposition")
		writeJSONWithCT(w, http.StatusInternalServerError,
			NewEnvelope(w, http.StatusInternalServerError, apperr.ErrInternal, "error.internal", http.StatusText(http.StatusInternalServerError)),
			ProblemContentType)
		return
	}
	flushBuf()
	if writeErr != nil {
		logutil.Errorf("write CSV export %s: %v", filename, writeErr)
	}
	if rowsErr != nil {
		logutil.Errorf("generate CSV export %s: %v — the file is TRUNCATED; status 200 is already on the wire", filename, rowsErr)
	}
}

func WriteDownloadHeaders(w http.ResponseWriter, contentType, filename string, size int64) {
	hdr := w.Header()
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("X-Content-Type-Options", "nosniff")
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	hdr.Set("Content-Type", contentType)
	hdr.Set("Content-Disposition", AttachmentFilename(filename))
	if size >= 0 {
		hdr.Set("Content-Length", strconv.FormatInt(size, 10))
	}
}

// WriteSSEHeaders sets standard Server-Sent Events headers (no proxy buffering).
func WriteSSEHeaders(w http.ResponseWriter) {
	hdr := w.Header()
	hdr.Set("Content-Type", "text/event-stream")
	hdr.Set("Cache-Control", "no-cache")
	hdr.Set("Connection", "keep-alive")
	hdr.Set("X-Accel-Buffering", "no")
}

func CSVTime(ts doctime.Instant) string {
	if !ts.Valid() {
		return ""
	}
	return ts.In(util.Location()).Format("2006-01-02 15:04:05")
}
