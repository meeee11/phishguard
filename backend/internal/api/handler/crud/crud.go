package crud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"phishguard/internal/api/dto"
	"phishguard/internal/api/response"
	"phishguard/internal/api/shared"
	"phishguard/internal/store"
	"phishguard/internal/util"
	"phishguard/pkg/apperr"
	"phishguard/pkg/i18n"
	"phishguard/pkg/msg"
	"phishguard/pkg/validator"
)

func NonNil[T any](s []T) []T {
	if s == nil {
		return make([]T, 0)
	}
	return s
}

func WriteListResponse[T any](w http.ResponseWriter, r *http.Request, items []T, total, page, pageSize int, listErr error, errKey string) {
	if listErr != nil {
		Internal(w, r, errKey, listErr)
		return
	}
	response.WriteJSON(w, http.StatusOK, store.PaginatedResponse[T]{Data: NonNil(items), Total: total, Page: page, PageSize: pageSize})
}

func WriteLookupError(w http.ResponseWriter, r *http.Request, err error, notFoundKey, failureKey string) {
	if errors.Is(err, store.ErrNotFound) {
		response.WriteAppError(w, r, apperr.NewNotFoundKey(msg.M(msg.Key(notFoundKey), nil)).WithCause(err))
		return
	}
	Internal(w, r, failureKey, err)
}

type (
	ErrRule struct {
		Target error
		Make   func(msg.Message) *apperr.AppError
		Key    msg.Key
	}
	CondKey struct {
		Bad bool
		Key string
	}
	ErrMap struct {
		Target error
		Code   apperr.ErrorCode
		Key    string
	}
)

func Tern[T any](cond bool, a, b T) T {
	if cond {
		return a
	}
	return b
}
func ErrKey(code apperr.ErrorCode, key string) error {
	return apperr.NewKey(code, msg.M(msg.Key(key), nil))
}
func WriteErr(w http.ResponseWriter, r *http.Request, err error) bool {
	if err != nil {
		response.WriteAppError(w, r, err)
	}
	return err != nil
}
func WriteValErr(w http.ResponseWriter, r *http.Request, err error) bool {
	return err != nil && WriteErr(w, r, apperr.NewValidation(err.Error()))
}
func WriteInternal(w http.ResponseWriter, r *http.Request, phrase string, err error) bool {
	return err != nil && WriteErr(w, r, apperr.NewInternal(phrase, err))
}
func WriteCond(w http.ResponseWriter, r *http.Request, checks ...CondKey) bool {
	for _, c := range checks {
		if c.Bad {
			return WriteErr(w, r, ErrKey(apperr.ErrValidation, c.Key))
		}
	}
	return false
}
func MatchErr(err error, rules ...ErrMap) error {
	for _, m := range rules {
		if errors.Is(err, m.Target) {
			return ErrKey(m.Code, m.Key)
		}
	}
	return nil
}
func WriteMapped(w http.ResponseWriter, r *http.Request, err error, phrase string, rules ...ErrMap) bool {
	if err == nil {
		return false
	}
	if mapped := MatchErr(err, rules...); mapped != nil {
		return WriteErr(w, r, mapped)
	}
	var ae *apperr.AppError
	if errors.As(err, &ae) {
		return WriteErr(w, r, ae)
	}
	return WriteInternal(w, r, phrase, err)
}
func WriteLookupMapped(w http.ResponseWriter, r *http.Request, err error, notFoundKey, failKey string, rules ...ErrMap) bool {
	if err == nil {
		return false
	}
	if mapped := MatchErr(err, rules...); mapped != nil {
		return WriteErr(w, r, mapped)
	}
	WriteLookupError(w, r, err, notFoundKey, failKey)
	return true
}
func WriteOrInternal(w http.ResponseWriter, r *http.Request, status int, v any, err error, phrase string) {
	if !WriteInternal(w, r, phrase, err) {
		response.WriteJSON(w, status, v)
	}
}

func Internal(w http.ResponseWriter, r *http.Request, key string, err error) {
	response.WriteAppError(w, r, apperr.NewInternal(apperr.LogPhrase(key), err))
}

func Audit(fn shared.AuditFn, r *http.Request, action, resourceType, resourceID, metadataJSON string) {
	if fn != nil {
		fn(r, action, resourceType, resourceID, metadataJSON)
	}
}

func GetByID[T any](w http.ResponseWriter, r *http.Request, id string, get func(context.Context, string) (T, error), notFoundKey, failKey string) (T, bool) {
	v, err := get(r.Context(), id)
	if err != nil {
		WriteLookupError(w, r, err, notFoundKey, failKey)
		return v, false
	}
	return v, true
}

func DecodeJSON[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var req T
	if err := Decode(r, &req); err != nil {
		response.WriteAppError(w, r, err)
		return req, false
	}
	return req, true
}

func DecodeValid[T interface {
	Validate(context.Context) *validator.Validator
}](w http.ResponseWriter, r *http.Request) (T, bool) {
	req, ok := DecodeJSON[T](w, r)
	if !ok {
		return req, false
	}
	if v := req.Validate(r.Context()); !v.Valid() {
		response.WriteValidationErrors(w, r, v.Errors())
		return req, false
	}
	return req, true
}

func BatchItemErrorMessage(ctx context.Context, err error, rules ...ErrRule) string {
	for _, rule := range rules {
		if errors.Is(err, rule.Target) {
			return rule.Make(msg.M(rule.Key, nil)).ClientMessage(ctx)
		}
	}
	var ae *apperr.AppError
	if errors.As(err, &ae) {
		return ae.ClientMessage(ctx)
	}
	if errors.Is(err, store.ErrNotFound) {
		return i18n.RenderCtx(ctx, msg.M("error.not_found", nil))
	}
	return i18n.RenderCtx(ctx, msg.M("error.internal", nil))
}

func RunBatchIDs(w http.ResponseWriter, r *http.Request, ids []string, op func(context.Context, string) error, rules []ErrRule, audit shared.AuditFn, action, resourceType string) {
	res := dto.BatchResultResponse{Succeeded: []string{}, Failed: []dto.BatchItemError{}}
	for _, id := range ids {
		if err := op(r.Context(), id); err != nil {
			res.Failed = append(res.Failed, dto.BatchItemError{ID: id, Error: BatchItemErrorMessage(r.Context(), err, rules...)})
		} else {
			res.Succeeded = append(res.Succeeded, id)
		}
	}
	if len(res.Succeeded) > 0 {
		Audit(audit, r, action, resourceType, "", fmt.Sprintf(`{"count":%d,"failed":%d}`, len(res.Succeeded), len(res.Failed)))
	}
	response.WriteJSON(w, http.StatusOK, res)
}

func BatchIDs(w http.ResponseWriter, r *http.Request, max int, op func(context.Context, string) error, audit shared.AuditFn, action, resourceType string) {
	req, ok := DecodeJSON[dto.BatchIDsRequest](w, r)
	if !ok {
		return
	}
	ids := shared.NormalizeBatchIDs(req.IDs, max)
	if len(ids) == 0 {
		response.WriteAppError(w, r, apperr.NewValidationKey(msg.M("batch.ids_required", nil)))
		return
	}
	RunBatchIDs(w, r, ids, op, nil, audit, action, resourceType)
}

func ExportPagedCSV[T any](w http.ResponseWriter, r *http.Request, st store.ReadTxRunner, filename string, cols []string, errWrap string, fetch func(snapCtx context.Context, page int) ([]T, int, error), emit func(snapCtx context.Context, batch []T, write func(...string)) int, onSuccess func(count int)) {
	done, ok := shared.BeginExport(w, r)
	if !ok {
		return
	}
	defer done()
	var (
		exported  int
		exportErr error
	)
	response.ExportCSV(w, filename, cols, func(write func(...string)) error {
		emitted := false
		wrappedWrite := func(fields ...string) {
			emitted = true
			write(fields...)
		}
		exportErr = shared.RunInReadSnapshot(r.Context(), st, func(snapCtx context.Context) error {
			snapCtx = store.WithSkipCount(snapCtx)
			return shared.ForEachPage(
				func(p int) ([]T, int, error) { return fetch(snapCtx, p) },
				func(items []T) error {
					exported += emit(snapCtx, items, wrappedWrite)
					return nil
				})
		})
		if exportErr != nil {
			if emitted && len(cols) > 0 {
				row := make([]string, len(cols))
				row[0] = util.Now().Format("2006-01-02 15:04:05")
				row[len(row)-1] = i18n.T(r.Context(), "export.truncated")
				write(row...)
			}
			if errWrap != "" {
				return fmt.Errorf("%s: %w", errWrap, exportErr)
			}
			return exportErr
		}
		return nil
	})
	if exportErr == nil && onSuccess != nil {
		onSuccess(exported)
	}
}

func EnsureRevision(w http.ResponseWriter, r *http.Request, expected, current int64) bool {
	if expected == 0 || expected == current {
		return true
	}
	response.WriteAppError(w, r, apperr.NewConflictKey(msg.M("error.revision_conflict", msg.Params{"revision": current})))
	return false
}

type (
	apiErr struct{ err error }
	valErr struct{ errs map[string][]string }
)

func Serve(w http.ResponseWriter, r *http.Request, fn func()) {
	defer func() {
		if rv := recover(); rv != nil {
			switch e := rv.(type) {
			case apiErr:
				response.WriteAppError(w, r, e.err)
			case valErr:
				response.WriteValidationErrors(w, r, e.errs)
			default:
				panic(rv)
			}
		}
	}()
	fn()
}

func Fail(err error) { panic(apiErr{err}) }
func Check(err error) {
	if err != nil {
		Fail(err)
	}
}
func CheckInt(err error, phrase string) {
	if err != nil {
		Fail(apperr.NewInternal(phrase, err))
	}
}
func ReqVal(ok bool, key msg.Key) {
	if !ok {
		Fail(apperr.NewValidationKey(msg.M(key, nil)))
	}
}
func ReqNF(ok bool, key msg.Key) {
	if !ok {
		Fail(apperr.NewNotFoundKey(msg.M(key, nil)))
	}
}
func ReqInt(ok bool, phrase string) {
	if !ok {
		Fail(apperr.NewInternal(phrase, nil))
	}
}
func Must[T any](v T, err error) T { CheckInt(err, "operation failed"); return v }
func MustDecode[T any](r *http.Request) T {
	var v T
	Check(Decode(r, &v))
	return v
}
func MustValid(v *validator.Validator) {
	if !v.Valid() {
		panic(valErr{v.Errors()})
	}
}
func MustDecodeValid[T interface {
	Validate(context.Context) *validator.Validator
}](r *http.Request) T {
	v := MustDecode[T](r)
	MustValid(v.Validate(r.Context()))
	return v
}
func MustLookupErr(err error, notFoundKey, failKey string) {
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			Fail(apperr.NewNotFoundKey(msg.M(msg.Key(notFoundKey), nil)).WithCause(err))
		}
		Fail(apperr.NewInternal(apperr.LogPhrase(failKey), err))
	}
}
func Lookup[T any](notFoundKey, failKey string, v T, err error) T {
	MustLookupErr(err, notFoundKey, failKey)
	return v
}
func MustMappedErr(err error, fallbackKey string, rules []ErrRule) {
	if err != nil {
		for _, rule := range rules {
			if errors.Is(err, rule.Target) {
				Fail(rule.Make(msg.M(rule.Key, nil)))
			}
		}
		Fail(apperr.NewInternal(apperr.LogPhrase(fallbackKey), err))
	}
}
func MustMapped[T any](v T, err error, fallbackKey string, rules []ErrRule) T {
	MustMappedErr(err, fallbackKey, rules)
	return v
}

func MustCheckOrgUnit(ctx context.Context, st store.Store, orgUnitID, failKey string, rules []ErrRule) {
	if orgUnitID == "" {
		return
	}
	if _, err := st.GetUnit(ctx, orgUnitID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			Fail(apperr.NewNotFoundKey(msg.M("org.not_found", nil)))
		}
		MustMappedErr(err, failKey, rules)
	}
}

func Decode(r *http.Request, dst any) error {
	body, err := readBodyBytes(r)
	if err != nil {
		return err
	}
	return decodeBodyBytes(body, dst)
}

func DecodeOptional(r *http.Request, dst any) error {
	if r == nil || r.Body == nil {
		return nil
	}
	body, err := readBodyBytes(r)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	return decodeBodyBytes(body, dst)
}

func readBodyBytes(r *http.Request) ([]byte, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		appErr := apperr.NewValidationKey(msg.M("error.invalid_body", nil)).WithCause(err)
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			appErr.HTTP = http.StatusRequestEntityTooLarge
		}
		return nil, appErr
	}
	return body, nil
}

func decodeBodyBytes(body []byte, dst any) error {
	if bytes.Contains(body, []byte("null")) {
		if path, found, syntaxErr := firstNullPathStreaming(body); syntaxErr != nil {
			return apperr.NewValidationKey(msg.M("error.invalid_body", nil)).WithCause(syntaxErr)
		} else if found {
			return apperr.NewValidationKey(msg.M("error.null_field", msg.Params{"path": path}))
		}
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return apperr.NewValidationKey(msg.M("error.invalid_body", nil)).WithCause(err)
	}
	return nil
}

func firstNullPathStreaming(body []byte) (string, bool, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	type frame struct {
		isArray, wantKey bool
		key              string
		idx              int
	}
	var stack []frame
	advance := func() {
		if n := len(stack); n > 0 {
			if stack[n-1].isArray {
				stack[n-1].idx++
			} else {
				stack[n-1].wantKey = true
			}
		}
	}
	formatPath := func(top frame) string {
		var sb strings.Builder
		for i, f := range append(stack[:len(stack)-1:len(stack)-1], top) {
			_ = i
			if f.isArray {
				fmt.Fprintf(&sb, "[%d]", f.idx)
			} else if f.key != "" {
				if sb.Len() > 0 {
					sb.WriteByte('.')
				}
				sb.WriteString(f.key)
			}
		}
		return sb.String()
	}
	sawRoot := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			if !sawRoot {
				return "", false, io.ErrUnexpectedEOF
			}
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		sawRoot = true
		if d, ok := tok.(json.Delim); ok && (d == '}' || d == ']') {
			if len(stack) == 0 {
				return "", false, fmt.Errorf("unexpected %q", d)
			}
			stack = stack[:len(stack)-1]
			advance()
			continue
		}
		if n := len(stack); n > 0 && !stack[n-1].isArray && stack[n-1].wantKey {
			k, ok := tok.(string)
			if !ok {
				return "", false, fmt.Errorf("expected object key string")
			}
			stack[n-1].key, stack[n-1].wantKey = k, false
			continue
		}
		if d, ok := tok.(json.Delim); ok && (d == '{' || d == '[') {
			stack = append(stack, frame{isArray: d == '[', wantKey: d == '{'})
			continue
		}
		if tok == nil && len(stack) > 0 {
			return formatPath(stack[len(stack)-1]), true, nil
		}
		advance()
	}
}
