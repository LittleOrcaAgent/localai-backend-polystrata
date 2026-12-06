package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"google.golang.org/grpc"

	pb "polystrata-backend/pb"
)

// Backend is LocalAI's gRPC backend in front of a PolyStrata server.
//
// PolyStrata ships its own HTTP API for every model family it runs, so this
// backend does not reimplement tokenizing, templates or sampling: LoadModel
// starts PolyStrata's server on the loopback and Predict forwards to it.
// That is what keeps every family PolyStrata supports available here without
// a line of Go per family.
type Backend struct {
	pb.UnimplementedBackendServer

	mu      sync.Mutex
	proc    *process
	cfg     *config
	loaded  bool
	lastErr error

	// progress is what LoadProgress reports while a load runs, so LocalAI
	// keeps extending the deadline instead of giving up on a slow model.
	progress atomic.Value
}

// setProgress records how far a load has got, from 0 to 1.
func (b *Backend) setProgress(f float64, stage string) {
	b.progress.Store(loadProgress{fraction: f, stage: stage})
}

type loadProgress struct {
	fraction float64
	stage    string
}

// LoadProgress answers while LoadModel is still running, from another
// goroutine: LocalAI polls it and extends the load's deadline while progress
// advances.
func (b *Backend) LoadProgress(ctx context.Context, _ *pb.HealthMessage) (*pb.LoadProgressResponse, error) {
	v, _ := b.progress.Load().(loadProgress)
	return &pb.LoadProgressResponse{Reported: v.fraction > 0, Progress: float32(v.fraction), Stage: v.stage}, nil
}

func NewBackend() *Backend { return &Backend{} }

func (b *Backend) LoadModel(ctx context.Context, opts *pb.ModelOptions) (*pb.Result, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.stopLocked()

	cfg, err := loadConfig(opts)
	if err != nil {
		b.lastErr = err
		return &pb.Result{Success: false, Message: err.Error()}, nil
	}
	logf("loading %s", cfg.describe())

	p, err := startProcess(cfg, b.setProgress)
	if err != nil {
		b.lastErr = err
		return &pb.Result{Success: false, Message: err.Error()}, nil
	}
	b.proc, b.cfg, b.loaded, b.lastErr = p, cfg, true, nil
	b.setProgress(1, "ready")
	logf("ready on 127.0.0.1:%d", p.port)
	return &pb.Result{Success: true, Message: fmt.Sprintf("PolyStrata on 127.0.0.1:%d", p.port)}, nil
}

func (b *Backend) Free(ctx context.Context, _ *pb.HealthMessage) (*pb.Result, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	was := b.loaded
	b.stopLocked()
	if !was {
		return &pb.Result{Success: true, Message: "nothing was loaded"}, nil
	}
	return &pb.Result{Success: true, Message: "stopped"}, nil
}

func (b *Backend) Health(ctx context.Context, _ *pb.HealthMessage) (*pb.Reply, error) {
	b.mu.Lock()
	p, loaded := b.proc, b.loaded
	b.mu.Unlock()
	if !loaded || p == nil || !p.alive() {
		// LocalAI compares this string with "OK" and refuses the backend
		// on anything else, so a backend that is up answers it even before
		// a model is loaded.
		return &pb.Reply{Message: []byte("OK")}, nil
	}
	return &pb.Reply{Message: []byte("OK")}, nil
}

func (b *Backend) Status(ctx context.Context, _ *pb.HealthMessage) (*pb.StatusResponse, error) {
	b.mu.Lock()
	p, loaded, lastErr := b.proc, b.loaded, b.lastErr
	b.mu.Unlock()
	switch {
	case lastErr != nil && !loaded:
		return &pb.StatusResponse{State: pb.StatusResponse_ERROR}, nil
	case !loaded || p == nil:
		return &pb.StatusResponse{State: pb.StatusResponse_UNINITIALIZED}, nil
	case !p.alive():
		return &pb.StatusResponse{State: pb.StatusResponse_ERROR}, nil
	case p.busy():
		return &pb.StatusResponse{State: pb.StatusResponse_BUSY}, nil
	}
	return &pb.StatusResponse{State: pb.StatusResponse_READY}, nil
}

func (b *Backend) Predict(ctx context.Context, opts *pb.PredictOptions) (*pb.Reply, error) {
	p, cfg, err := b.running()
	if err != nil {
		return nil, err
	}
	body, err := requestBody(opts, false, cfg.limitImages)
	if err != nil {
		return nil, err
	}
	var out completion
	if err := p.postJSON(ctx, "/v1/chat/completions", body, &out); err != nil {
		return nil, err
	}
	return out.reply(), nil
}

func (b *Backend) PredictStream(opts *pb.PredictOptions, srv grpc.ServerStreamingServer[pb.Reply]) error {
	p, cfg, err := b.running()
	if err != nil {
		return err
	}
	body, err := requestBody(opts, true, cfg.limitImages)
	if err != nil {
		return err
	}
	return p.postStream(srv.Context(), "/v1/chat/completions", body, func(c *completion) error {
		// A chunk with no text (the one that only says why the answer ended)
		// would reach LocalAI as an empty delta and be rendered as null.
		if c == nil || c.empty() {
			return nil
		}
		return srv.Send(c.reply())
	}, func(u *completion) error {
		// The token counts go out last: LocalAI keeps the usage of the last
		// Reply it saw, so an earlier one would be overwritten with zeros.
		return srv.Send(u.usage())
	})
}

// running is the process a request goes to, and the config it was loaded with,
// or why there is none.
func (b *Backend) running() (*process, *config, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.loaded || b.proc == nil || b.cfg == nil {
		return nil, nil, errors.New("polystrata: no model is loaded")
	}
	if !b.proc.alive() {
		return nil, nil, errors.New("polystrata: the PolyStrata server stopped; load the model again")
	}
	return b.proc, b.cfg, nil
}

func (b *Backend) stopLocked() {
	if b.proc != nil {
		b.proc.stop()
	}
	b.proc, b.cfg, b.loaded = nil, nil, false
}

// completion is the part of PolyStrata's answer this backend reads.
type completion struct {
	Choices []struct {
		Delta   chatMessage `json:"delta"`
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Timings struct {
		PromptMS  float64 `json:"prompt_ms"`
		PredictMS float64 `json:"predicted_ms"`
	} `json:"timings"`
}

type chatMessage struct {
	Content          string         `json:"content"`
	ReasoningContent string         `json:"reasoning_content"`
	ToolCalls        []toolCallPart `json:"tool_calls"`
}

// toolCallPart is PolyStrata's tool call shape: the OpenAI one, with the
// function nested, and index and id only on a streamed call.
type toolCallPart struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// parts is what one of PolyStrata's answers carries: a streaming chunk uses
// delta, a whole answer uses message.
func (c *completion) parts() (content, reasoning string, calls []toolCallPart) {
	if len(c.Choices) == 0 {
		return "", "", nil
	}
	ch := c.Choices[0]
	content, reasoning, calls = ch.Delta.Content, ch.Delta.ReasoningContent, ch.Delta.ToolCalls
	if content == "" {
		content = ch.Message.Content
	}
	if reasoning == "" {
		reasoning = ch.Message.ReasoningContent
	}
	if len(calls) == 0 {
		calls = ch.Message.ToolCalls
	}
	return content, reasoning, calls
}

// empty reports an answer that carries no text at all: the last chunk of a
// stream says only why it ended, and LocalAI would render it as a null chunk.
func (c *completion) empty() bool {
	content, reasoning, calls := c.parts()
	return content == "" && reasoning == "" && len(calls) == 0
}

// hasUsage reports the trailing counts-only chunk PolyStrata sends when the
// request asked for stream_options.include_usage.
func (c *completion) hasUsage() bool {
	return c.Usage.PromptTokens > 0 || c.Usage.CompletionTokens > 0
}

// usage is the counts-only Reply for that chunk. LocalAI copies PromptTokens
// and Tokens off every Reply it receives and keeps the last, so these values
// have to come last on the stream and carry the totals.
func (c *completion) usage() *pb.Reply {
	return &pb.Reply{
		Tokens:       int32(c.Usage.CompletionTokens),
		PromptTokens: int32(c.Usage.PromptTokens),
	}
}

func (c *completion) reply() *pb.Reply {
	content, reasoning, calls := c.parts()
	r := &pb.Reply{
		Tokens:                 int32(c.Usage.CompletionTokens),
		PromptTokens:           int32(c.Usage.PromptTokens),
		TimingPromptProcessing: c.Timings.PromptMS,
		TimingTokenGeneration:  c.Timings.PredictMS,
	}
	if content != "" {
		r.Message = []byte(content)
	}
	if content != "" || reasoning != "" || len(calls) > 0 {
		d := &pb.ChatDelta{Content: content, ReasoningContent: reasoning}
		for _, t := range calls {
			d.ToolCalls = append(d.ToolCalls, &pb.ToolCallDelta{
				Index:     int32(t.Index),
				Id:        t.ID,
				Name:      t.Function.Name,
				Arguments: t.Function.Arguments,
			})
		}
		r.ChatDeltas = []*pb.ChatDelta{d}
	}
	return r
}

// requestBody turns LocalAI's request into PolyStrata's chat completion body.
//
// LocalAI renders the template itself unless the model config asks otherwise,
// so a Prompt arrives already formatted; PolyStrata would then apply its own
// template on top. The model config therefore sets a passthrough template and
// the messages reach here as they are.
func requestBody(opts *pb.PredictOptions, stream bool, limitImages int) ([]byte, error) {
	body := map[string]any{"stream": stream}
	if stream {
		// PolyStrata sends the token counts only when this is asked for, as one
		// last chunk with no choices; LocalAI reads them from the final Reply.
		body["stream_options"] = map[string]any{"include_usage": true}
	}

	images := imageParts(limitPictures(opts.GetImages(), limitImages))
	if msgs := opts.GetMessages(); len(msgs) > 0 {
		out := make([]map[string]any, 0, len(msgs))
		for _, m := range msgs {
			msg := map[string]any{"role": m.GetRole(), "content": m.GetContent()}
			if m.GetToolCallId() != "" {
				msg["tool_call_id"] = m.GetToolCallId()
			}
			if m.GetName() != "" {
				msg["name"] = m.GetName()
			}
			out = append(out, msg)
		}
		attachImages(out, images)
		body["messages"] = out
	} else if p := opts.GetPrompt(); p != "" {
		body["messages"] = attachImages([]map[string]any{{"role": "user", "content": p}}, images)
	} else {
		return nil, errors.New("polystrata: the request carries neither messages nor a prompt")
	}

	meta := opts.GetMetadata()
	blob := templateKwargs(meta)

	if n := opts.GetTokens(); n > 0 {
		body["max_tokens"] = n
	} else if n := settingInt(meta, blob, "max_tokens", "max_completion_tokens"); n > 0 {
		body["max_tokens"] = n
	}
	if v := settingString(meta, blob, "reasoning_effort"); v != "" {
		body["reasoning_effort"] = v
	}
	if v, ok := settingBool(meta, blob, "enable_thinking"); ok {
		body["enable_thinking"] = v
	}
	if n := settingInt(meta, blob, "reasoning_budget_tokens", "thinking_budget",
		"thinking_budget_tokens", "thinking_token_budget"); n != 0 {
		body["reasoning_budget_tokens"] = n
	}
	if v := opts.GetTemperature(); v != 0 {
		body["temperature"] = v
	}
	if v := opts.GetTopP(); v != 0 {
		body["top_p"] = v
	}
	if v := opts.GetTopK(); v > 0 {
		body["top_k"] = v
	}
	if v := opts.GetMinP(); v > 0 {
		body["min_p"] = v
	}
	if v := opts.GetSeed(); v != 0 {
		body["seed"] = v
	}
	if v := opts.GetFrequencyPenalty(); v != 0 {
		body["frequency_penalty"] = v
	}
	if v := opts.GetPresencePenalty(); v != 0 {
		body["presence_penalty"] = v
	}
	if stops := opts.GetStopPrompts(); len(stops) > 0 {
		body["stop"] = stops
	}
	if tools := opts.GetTools(); tools != "" {
		var parsed any
		if err := json.Unmarshal([]byte(tools), &parsed); err == nil {
			body["tools"] = parsed
		}
	}
	if tc := opts.GetToolChoice(); tc != "" {
		var parsed any
		if err := json.Unmarshal([]byte(tc), &parsed); err == nil {
			body["tool_choice"] = parsed
		}
	}
	return json.Marshal(body)
}

// limitPictures keeps the first n pictures: 0 or less is no limit.
func limitPictures(images []string, n int) []string {
	if n <= 0 || len(images) <= n {
		return images
	}
	return images[:n]
}

// imageParts turns LocalAI's pictures into OpenAI image parts.
func imageParts(images []string) []map[string]any {
	out := make([]map[string]any, 0, len(images))
	for _, uri := range images {
		if strings.TrimSpace(uri) == "" {
			continue
		}
		out = append(out, map[string]any{"type": "image_url", "image_url": map[string]any{"url": imageSource(uri)}})
	}
	return out
}

// imageSource is what PolyStrata loads: a data: URL, an http(s) URL or a local
// path as it is, and bare base64 as a data: URL. LocalAI strips the data:
// prefix before handing the pictures over, and PolyStrata rejects bare base64,
// so the prefix goes back on. The MIME type is ignored there, which reads the
// file's own header instead.
func imageSource(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "data:") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return s
	}
	if looksLikePath(s) {
		return s
	}
	return "data:image/png;base64," + s
}

// looksLikePath tells a file path from bare base64, which carries no prefix.
func looksLikePath(s string) bool {
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "./") ||
		strings.HasPrefix(s, "../") || strings.HasPrefix(s, "~/") {
		return true
	}
	return len(s) > 2 && s[1] == ':' && (s[2] == '\\' || s[2] == '/')
}

// attachImages puts the pictures on the last user message: LocalAI hands them
// over as one flat list, so which turn they belonged to is not known here.
func attachImages(msgs []map[string]any, images []map[string]any) []map[string]any {
	if len(images) == 0 {
		return msgs
	}
	target := -1
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i]["role"] == "user" {
			target = i
			break
		}
	}
	if target < 0 {
		return msgs
	}
	text, _ := msgs[target]["content"].(string)
	parts := make([]map[string]any, 0, len(images)+1)
	if text != "" {
		parts = append(parts, map[string]any{"type": "text", "text": text})
	}
	parts = append(parts, images...)
	msgs[target]["content"] = parts
	return msgs
}

// templateKwargs is LocalAI's chat_template_kwargs blob, the model's own
// thinking settings; a request's bare metadata keys override them.
func templateKwargs(meta map[string]string) map[string]any {
	raw, ok := meta["chat_template_kwargs"]
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil
	}
	return out
}

// settingInt is the first of these names that parses as a number: the request's
// own metadata first, then the same names in chat_template_kwargs.
func settingInt(meta map[string]string, blob map[string]any, keys ...string) int {
	for _, k := range keys {
		if raw, ok := meta[k]; ok {
			if n, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil {
				return n
			}
		}
	}
	for _, k := range keys {
		switch v := blob[k].(type) {
		case float64:
			return int(v)
		case string:
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				return n
			}
		}
	}
	return 0
}

// settingString is the first of these names that is set, metadata first.
func settingString(meta map[string]string, blob map[string]any, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(meta[k]); v != "" {
			return v
		}
	}
	for _, k := range keys {
		if v, ok := blob[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// settingBool reads a flag: true/false or 1/0, metadata first.
func settingBool(meta map[string]string, blob map[string]any, key string) (bool, bool) {
	if raw, ok := meta[key]; ok {
		if v, ok := parseBool(raw); ok {
			return v, true
		}
	}
	switch v := blob[key].(type) {
	case bool:
		return v, true
	case string:
		return parseBool(v)
	}
	return false, false
}

func parseBool(raw string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1", "yes", "on":
		return true, true
	case "false", "0", "no", "off":
		return false, true
	}
	return false, false
}

func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[polystrata] "+format+"\n", args...)
}
