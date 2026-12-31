package logx

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"regexp"
	"strings"
	"time"
)

const sensitiveKeys = `(?:access_?token|refresh_?token|token|auth_key|signature|api_?key)`

var sensitiveQueryRe = regexp.MustCompile(`(?i)((?:^|[?&])` + sensitiveKeys + `=)[^&\s"'<>]+`)
var sensitiveFieldRe = regexp.MustCompile(`(?i)^` + sensitiveKeys + `$`)

func redactLogText(text string) string {
	if !strings.Contains(text, "=") {
		return text
	}
	return sensitiveQueryRe.ReplaceAllString(text, "${1}***")
}

// 日志会异步写盘，脱敏时不能修改调用方的 map 或切片。
func redactAny(value any, depth int) any {
	if depth > 32 {
		return "***"
	}
	if err, ok := value.(error); ok {
		return redactLogText(err.Error())
	}
	// slog.Any 也会接收 []map[string]string、http.Header 等具体容器类型。
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.String:
		return redactLogText(v.String())
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String || v.IsNil() {
			return value
		}
		out := make(map[string]any, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			key := iter.Key().String()
			if sensitiveFieldRe.MatchString(key) {
				out[key] = "***"
			} else {
				out[key] = redactAny(iter.Value().Interface(), depth+1)
			}
		}
		return out
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 || (v.Kind() == reflect.Slice && v.IsNil()) {
			return value
		}
		out := make([]any, v.Len())
		for i := range out {
			out[i] = redactAny(v.Index(i).Interface(), depth+1)
		}
		return out
	}
	return value
}

type multiHandler struct {
	stdout slog.Handler
	file   slog.Handler
}

func newMultiHandler(stdout slog.Handler, storage *Storage, level *slog.LevelVar) *multiHandler {
	return &multiHandler{
		stdout: stdout,
		file:   &fileHandler{storage: storage, level: level},
	}
}

func (h *multiHandler) Enabled(_ context.Context, level slog.Level) bool {
	return h.stdout.Enabled(context.Background(), level)
}

func (h *multiHandler) Handle(ctx context.Context, r slog.Record) error {
	if h.stdout.Enabled(ctx, r.Level) {
		_ = h.stdout.Handle(ctx, r)
	}
	return h.file.Handle(ctx, r)
}

func (h *multiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &multiHandler{
		stdout: h.stdout.WithAttrs(attrs),
		file:   h.file.WithAttrs(attrs),
	}
}

func (h *multiHandler) WithGroup(name string) slog.Handler {
	return &multiHandler{
		stdout: h.stdout.WithGroup(name),
		file:   h.file.WithGroup(name),
	}
}

type fileHandler struct {
	storage *Storage
	level   *slog.LevelVar
	attrs   []slog.Attr
	groups  []string
}

func (h *fileHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.level.Level()
}

func (h *fileHandler) Handle(_ context.Context, r slog.Record) error {
	if !h.Enabled(context.Background(), r.Level) {
		return nil
	}
	e := recordToEntry(r, h.attrs, h.groups)
	h.storage.Enqueue(e)
	return nil
}

func (h *fileHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	dup := *h
	dup.attrs = append(append([]slog.Attr{}, h.attrs...), attrs...)
	return &dup
}

func (h *fileHandler) WithGroup(name string) slog.Handler {
	dup := *h
	dup.groups = append(append([]string{}, h.groups...), name)
	return &dup
}

func recordToEntry(r slog.Record, baseAttrs []slog.Attr, groups []string) Entry {
	attrs := append([]slog.Attr{}, baseAttrs...)
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, a)
		return true
	})

	e := Entry{
		Timestamp: r.Time.Format(time.RFC3339),
		Level:     LevelToInt(r.Level),
		Module:    string(ModuleSystem),
		Message:   redactLogText(r.Message),
		Details:   map[string]any{},
	}

	for _, a := range attrs {
		key := a.Key
		if len(groups) > 0 {
			key = groups[0] + "." + key
		}
		switch key {
		case "module":
			e.Module = redactLogText(a.Value.String())
		case "account_id":
			e.AccountID = attrAny(a)
		case "driver_name", "driver":
			e.DriverName = attrAny(a)
		default:
			e.Details[key] = attrAny(a)
		}
	}
	if len(e.Details) == 0 {
		e.Details = nil
	}
	return e
}

func attrAny(a slog.Attr) any {
	a = redactSlogAttr(a)
	switch a.Value.Kind() {
	case slog.KindDuration:
		return a.Value.Duration().String()
	case slog.KindTime:
		return a.Value.Time().Format(time.RFC3339)
	case slog.KindGroup:
		fields := map[string]any{}
		for _, a := range a.Value.Group() {
			fields[a.Key] = attrAny(a)
		}
		return fields
	default:
		return a.Value.Any()
	}
}

func newStdoutHandler(w io.Writer, lv *slog.LevelVar) slog.Handler {
	return slog.NewTextHandler(w, &slog.HandlerOptions{
		Level: lv,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if a.Key == slog.TimeKey {
				return slog.String("time", a.Value.Time().Format("15:04:05"))
			}
			if len(groups) == 0 && a.Key == slog.MessageKey {
				return slog.String(slog.MessageKey, redactLogText(a.Value.String()))
			}
			return redactSlogAttr(a)
		},
	})
}

func redactSlogAttr(a slog.Attr) slog.Attr {
	if sensitiveFieldRe.MatchString(a.Key) {
		return slog.String(a.Key, "***")
	}
	a.Value = a.Value.Resolve()
	switch a.Value.Kind() {
	case slog.KindString:
		a.Value = slog.StringValue(redactLogText(a.Value.String()))
	case slog.KindAny:
		a.Value = slog.AnyValue(redactAny(a.Value.Any(), 0))
	}
	return a
}
