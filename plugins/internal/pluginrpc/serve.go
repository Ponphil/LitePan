package pluginrpc

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
)

type Request struct {
	Type      string         `json:"type"`
	RequestID string         `json:"request_id"`
	Tool      string         `json:"tool"`
	Input     map[string]any `json:"input"`
}

type response struct {
	Type      string  `json:"type"`
	RequestID *string `json:"request_id,omitempty"`
	Message   string  `json:"message,omitempty"`
	Result    any     `json:"result,omitempty"`
}

type Options struct {
	MaxLine   int
	RequireID bool
}

func Serve(opts Options, handle func(Request) (any, error)) error {
	return serve(os.Stdin, os.Stdout, opts, handle)
}

func serve(in io.Reader, out io.Writer, opts Options, handle func(Request) (any, error)) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64<<10), opts.MaxLine)
	writer := json.NewEncoder(out)
	for scanner.Scan() {
		var req Request
		err := json.Unmarshal(scanner.Bytes(), &req)
		reply := response{Type: "error"}
		switch {
		case err != nil || (!opts.RequireID && req.Type != "invoke"):
			req.RequestID = ""
			reply.Message = "请求格式不正确"
		case opts.RequireID && (req.Type != "invoke" || req.RequestID == ""):
			reply.Message = "请求类型不正确"
		default:
			result, err := handle(req)
			if err != nil {
				reply.Message = err.Error()
			} else {
				reply.Type, reply.Result = "result", result
			}
		}
		// 要求编号的插件在格式错误时也会返回空的 request_id。
		if opts.RequireID || req.RequestID != "" {
			reply.RequestID = &req.RequestID
		}
		if err := writer.Encode(reply); err != nil {
			return err
		}
	}
	return scanner.Err()
}
