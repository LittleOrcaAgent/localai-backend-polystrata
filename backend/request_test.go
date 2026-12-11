package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pb "polystrata-backend/pb"
)

func body(t *testing.T, opts *pb.PredictOptions) map[string]any {
	t.Helper()
	return bodyWith(t, opts, 0)
}

// bodyWith is body() with a picture limit, as LoadModel would have set it.
func bodyWith(t *testing.T, opts *pb.PredictOptions, limitImages int) map[string]any {
	t.Helper()
	raw, err := requestBody(opts, false, limitImages)
	if err != nil {
		t.Fatalf("requestBody: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("the body is not JSON: %v", err)
	}
	return out
}

func messages(t *testing.T, body map[string]any) []map[string]any {
	t.Helper()
	raw, ok := body["messages"].([]any)
	if !ok {
		t.Fatalf("no messages in the body: %v", body)
	}
	out := make([]map[string]any, 0, len(raw))
	for _, m := range raw {
		out = append(out, m.(map[string]any))
	}
	return out
}

func TestImagesBecomeContentParts(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "what is this?"}},
		Images:   []string{"data:image/png;base64,AAAA", "data:image/png;base64,BBBB"},
	}
	msgs := messages(t, body(t, opts))
	parts, ok := msgs[0]["content"].([]any)
	if !ok {
		t.Fatalf("content must become an array when pictures are present, got %T", msgs[0]["content"])
	}
	if len(parts) != 3 {
		t.Fatalf("one text part and two pictures expected, got %d", len(parts))
	}
	first := parts[0].(map[string]any)
	if first["type"] != "text" || first["text"] != "what is this?" {
		t.Fatalf("the text part must come first: %v", first)
	}
	for _, p := range parts[1:] {
		part := p.(map[string]any)
		if part["type"] != "image_url" {
			t.Fatalf("an image part must say image_url: %v", part)
		}
		if _, ok := part["image_url"].(map[string]any)["url"]; !ok {
			t.Fatalf("an image part needs its url: %v", part)
		}
	}
}

func TestNoImagesKeepsStringContent(t *testing.T) {
	opts := &pb.PredictOptions{Messages: []*pb.Message{{Role: "user", Content: "plain"}}}
	msgs := messages(t, body(t, opts))
	if got, ok := msgs[0]["content"].(string); !ok || got != "plain" {
		t.Fatalf("without pictures the content stays a string, got %T %v", msgs[0]["content"], msgs[0]["content"])
	}
}

func TestImagesGoOnTheLastUserMessage(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{
			{Role: "user", Content: "first"},
			{Role: "assistant", Content: "ok"},
			{Role: "user", Content: "look at this"},
		},
		Images: []string{"data:image/png;base64,AAAA"},
	}
	msgs := messages(t, body(t, opts))
	if _, ok := msgs[0]["content"].(string); !ok {
		t.Fatal("an earlier user message must keep its string content")
	}
	if _, ok := msgs[2]["content"].([]any); !ok {
		t.Fatal("the pictures belong on the last user message")
	}
}

func TestReasoningEffortIsForwarded(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "hi"}},
		Metadata: map[string]string{"reasoning_effort": "high"},
	}
	if got := body(t, opts)["reasoning_effort"]; got != "high" {
		t.Fatalf("reasoning_effort must reach the body: got %v", got)
	}
}

func TestEnableThinkingIsABool(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "hi"}},
		Metadata: map[string]string{"enable_thinking": "false"},
	}
	if got := body(t, opts)["enable_thinking"]; got != false {
		t.Fatalf("enable_thinking must be a bool false, got %T %v", got, got)
	}
}

func TestBudgetAliases(t *testing.T) {
	for _, key := range []string{"reasoning_budget_tokens", "thinking_budget", "thinking_budget_tokens", "thinking_token_budget"} {
		opts := &pb.PredictOptions{
			Messages: []*pb.Message{{Role: "user", Content: "hi"}},
			Metadata: map[string]string{key: "2048"},
		}
		if got := body(t, opts)["reasoning_budget_tokens"]; got != float64(2048) {
			t.Fatalf("%s must reach reasoning_budget_tokens, got %v", key, got)
		}
	}
}

func TestBudgetPriority(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "hi"}},
		Metadata: map[string]string{"thinking_budget": "512", "reasoning_budget_tokens": "4096"},
	}
	if got := body(t, opts)["reasoning_budget_tokens"]; got != float64(4096) {
		t.Fatalf("reasoning_budget_tokens wins over thinking_budget, got %v", got)
	}
}

func TestBadBudgetIsNotSent(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "hi"}},
		Metadata: map[string]string{"reasoning_budget_tokens": "not-a-number"},
	}
	if _, ok := body(t, opts)["reasoning_budget_tokens"]; ok {
		t.Fatal("a value that does not parse must not be sent")
	}
}

func TestZeroTokensSendsNoMaxTokens(t *testing.T) {
	opts := &pb.PredictOptions{Messages: []*pb.Message{{Role: "user", Content: "hi"}}, Tokens: 0}
	if _, ok := body(t, opts)["max_tokens"]; ok {
		t.Fatal("no max_tokens means unlimited on PolyStrata's side, so it must be left out")
	}
}

func TestNegativeTokensSendsNoMaxTokens(t *testing.T) {
	opts := &pb.PredictOptions{Messages: []*pb.Message{{Role: "user", Content: "hi"}}, Tokens: -1}
	if _, ok := body(t, opts)["max_tokens"]; ok {
		t.Fatal("-1 means unlimited too, so it must be left out")
	}
}

func TestPositiveTokensWins(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "hi"}},
		Tokens:   128,
		Metadata: map[string]string{"max_tokens": "999"},
	}
	if got := body(t, opts)["max_tokens"]; got != float64(128) {
		t.Fatalf("the request's own tokens win over metadata, got %v", got)
	}
}

func TestMetadataMaxTokensWhenTheRequestHasNone(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "hi"}},
		Metadata: map[string]string{"max_completion_tokens": "256"},
	}
	if got := body(t, opts)["max_tokens"]; got != float64(256) {
		t.Fatalf("metadata max_completion_tokens must be used when the request has none, got %v", got)
	}
}

func TestVisionTokensReachesSetupArgs(t *testing.T) {
	cfg := &config{app: "/x", python: "/x/python3", modelDir: "/models", dataDir: "/data", visionTokens: 512}
	args, err := setupArgs(cfg, 8080, "key")
	if err != nil {
		t.Fatalf("setupArgs: %v", err)
	}
	found := false
	for i, a := range args {
		if a == "--vision-tokens" {
			if i+1 >= len(args) || args[i+1] != "512" {
				t.Fatalf("--vision-tokens must carry its value: %v", args)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("vision_tokens must reach setup.py: %v", args)
	}
}

func TestNoVisionTokensNoFlag(t *testing.T) {
	cfg := &config{app: "/x", python: "/x/python3", modelDir: "/models", dataDir: "/data"}
	args, _ := setupArgs(cfg, 8080, "key")
	for _, a := range args {
		if a == "--vision-tokens" {
			t.Fatalf("no vision_tokens must add no flag: %v", args)
		}
	}
}

func TestBareBase64BecomesADataURL(t *testing.T) {
	// LocalAI strips the data: prefix, so this is what PredictOptions.Images
	// really carries.
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "what colour?"}},
		Images:   []string{"iVBORw0KGgoAAAANSUhEUgAAAEAAAABACAYAAACqaXHe"},
	}
	msgs := messages(t, body(t, opts))
	parts := msgs[0]["content"].([]any)
	url := parts[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	want := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAEAAAABACAYAAACqaXHe"
	if url != want {
		t.Fatalf("bare base64 must get the data: prefix back, got %q", url)
	}
}

func TestImageSourcesAreLeftAlone(t *testing.T) {
	cases := map[string]string{
		"data:image/jpeg;base64,AAAA":   "data:image/jpeg;base64,AAAA",
		"https://example.invalid/x.png": "https://example.invalid/x.png",
		"http://example.invalid/x.png":  "http://example.invalid/x.png",
	}
	for in, want := range cases {
		if got := imageSource(in); got != want {
			t.Fatalf("imageSource(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJPEGBase64IsNotMistakenForAPath(t *testing.T) {
	// JPEG base64 always starts "/9j/", which a path test read as an absolute
	// path, so the picture reached PolyStrata unprefixed and it answered 400.
	const jpeg = "/9j/4AAQSkZJRgABAQEAYABgAAD"
	if got := imageSource(jpeg); got != "data:image/png;base64,"+jpeg {
		t.Fatalf("a JPEG's bare base64 must get the data: prefix, got %q", got)
	}
}

func TestChatTemplateKwargsCarriesBudgetAndEffort(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "hi"}},
		Metadata: map[string]string{
			"chat_template_kwargs": `{"reasoning_budget_tokens":2048,"reasoning_effort":"low","enable_thinking":true}`,
		},
	}
	b := body(t, opts)
	if got := b["reasoning_budget_tokens"]; got != float64(2048) {
		t.Fatalf("the blob's budget must reach the body, got %v", got)
	}
	if got := b["reasoning_effort"]; got != "low" {
		t.Fatalf("the blob's effort must reach the body, got %v", got)
	}
	if got := b["enable_thinking"]; got != true {
		t.Fatalf("the blob's enable_thinking must reach the body, got %v", got)
	}
}

func TestChatTemplateKwargsAliases(t *testing.T) {
	for _, key := range []string{"reasoning_budget_tokens", "thinking_budget", "thinking_budget_tokens", "thinking_token_budget"} {
		opts := &pb.PredictOptions{
			Messages: []*pb.Message{{Role: "user", Content: "hi"}},
			Metadata: map[string]string{"chat_template_kwargs": `{"` + key + `":512}`},
		}
		if got := body(t, opts)["reasoning_budget_tokens"]; got != float64(512) {
			t.Fatalf("blob alias %s must reach the body, got %v", key, got)
		}
	}
}

func TestBareMetadataBeatsTheBlob(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "hi"}},
		Metadata: map[string]string{
			"chat_template_kwargs":    `{"reasoning_budget_tokens":2048,"reasoning_effort":"low","enable_thinking":true}`,
			"reasoning_budget_tokens": "64",
			"reasoning_effort":        "high",
			"enable_thinking":         "false",
		},
	}
	b := body(t, opts)
	if got := b["reasoning_budget_tokens"]; got != float64(64) {
		t.Fatalf("the request's own budget wins over the blob, got %v", got)
	}
	if got := b["reasoning_effort"]; got != "high" {
		t.Fatalf("the request's own effort wins over the blob, got %v", got)
	}
	if got := b["enable_thinking"]; got != false {
		t.Fatalf("the request's own enable_thinking wins over the blob, got %v", got)
	}
}

func TestBrokenChatTemplateKwargsIsIgnored(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "hi"}},
		Metadata: map[string]string{"chat_template_kwargs": "{not json"},
	}
	b := body(t, opts)
	if _, ok := b["reasoning_budget_tokens"]; ok {
		t.Fatal("a blob that does not parse must be ignored, not sent")
	}
	if _, ok := b["reasoning_effort"]; ok {
		t.Fatal("a blob that does not parse must be ignored, not sent")
	}
}

func TestLimitImagePerPromptTruncates(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "three pictures"}},
		Images:   []string{"AAAA", "BBBB", "CCCC"},
	}
	msgs := messages(t, bodyWith(t, opts, 2))
	parts := msgs[0]["content"].([]any)
	// one text part plus the two pictures that were kept
	if len(parts) != 3 {
		t.Fatalf("a limit of 2 must keep two pictures, got %d parts", len(parts))
	}
	url := parts[2].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	if url != "data:image/png;base64,BBBB" {
		t.Fatalf("the first two pictures are the ones kept, got %q", url)
	}
}

func TestNoLimitKeepsEveryPicture(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "three pictures"}},
		Images:   []string{"AAAA", "BBBB", "CCCC"},
	}
	for _, limit := range []int{0, -1} {
		msgs := messages(t, bodyWith(t, opts, limit))
		parts := msgs[0]["content"].([]any)
		if len(parts) != 4 {
			t.Fatalf("limit %d means no limit, got %d parts", limit, len(parts))
		}
	}
}

func TestLimitAboveCountKeepsThemAll(t *testing.T) {
	opts := &pb.PredictOptions{
		Messages: []*pb.Message{{Role: "user", Content: "two pictures"}},
		Images:   []string{"AAAA", "BBBB"},
	}
	msgs := messages(t, bodyWith(t, opts, 10))
	if parts := msgs[0]["content"].([]any); len(parts) != 3 {
		t.Fatalf("a limit larger than the list keeps every picture, got %d parts", len(parts))
	}
}

func TestRopeReachesSetupArgs(t *testing.T) {
	cfg := &config{app: "/x", python: "/x/python3", modelDir: "/models", dataDir: "/data",
		ropeScaling: "yarn", ropeScale: 1.5}
	args, err := setupArgs(cfg, 8080, "key")
	if err != nil {
		t.Fatalf("setupArgs: %v", err)
	}
	want := map[string]string{"--rope-scaling": "yarn", "--rope-scale": "1.5"}
	for flag, value := range want {
		found := false
		for i, a := range args {
			if a == flag {
				if i+1 >= len(args) || args[i+1] != value {
					t.Fatalf("%s must carry %q: %v", flag, value, args)
				}
				found = true
			}
		}
		if !found {
			t.Fatalf("%s must reach setup.py: %v", flag, args)
		}
	}
}

func TestNoRopeAddsNoFlag(t *testing.T) {
	cfg := &config{app: "/x", python: "/x/python3", modelDir: "/models", dataDir: "/data"}
	args, _ := setupArgs(cfg, 8080, "key")
	for _, a := range args {
		if a == "--rope-scaling" || a == "--rope-scale" {
			t.Fatalf("no rope settings must add no flag: %v", args)
		}
	}
}

func TestZeroRopeScaleIsNotPassed(t *testing.T) {
	cfg := &config{app: "/x", python: "/x/python3", modelDir: "/models", dataDir: "/data",
		ropeScaling: "linear", ropeScale: 0}
	args, _ := setupArgs(cfg, 8080, "key")
	for _, a := range args {
		if a == "--rope-scale" {
			t.Fatalf("a zero scale means unset and must not be passed: %v", args)
		}
	}
}

func TestRopeScaleKeepsFractionalValue(t *testing.T) {
	cfg := &config{app: "/x", python: "/x/python3", modelDir: "/models", dataDir: "/data",
		ropeScaling: "linear", ropeScale: 1.25}
	args, _ := setupArgs(cfg, 8080, "key")
	for i, a := range args {
		if a == "--rope-scale" {
			if i+1 >= len(args) || args[i+1] != "1.25" {
				t.Fatalf("a fractional scale must survive: %v", args)
			}
			return
		}
	}
	t.Fatalf("--rope-scale missing: %v", args)
}

func TestLimitImagesFromModelOptions(t *testing.T) {
	// LocalAI fills LimitImagePerPrompt at LoadModel, so loadConfig is where
	// the backend learns it.
	opts := &pb.ModelOptions{
		Model:               "/models/x.gguf",
		Options:             []string{"app:/opt/polystrata"},
		LimitImagePerPrompt: 3,
		RopeScaling:         "yarn",
		RopeFreqScale:       1.5,
	}
	c, err := loadConfig(opts)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if c.limitImages != 3 {
		t.Fatalf("limitImages must come from ModelOptions, got %d", c.limitImages)
	}
	if c.ropeScaling != "yarn" {
		t.Fatalf("ropeScaling must come from ModelOptions, got %q", c.ropeScaling)
	}
	if c.ropeScale != 1.5 {
		t.Fatalf("ropeScale must come from ModelOptions, got %v", c.ropeScale)
	}
}

func argsHave(args []string, flag string) (string, bool) {
	for i, a := range args {
		if a == flag {
			if i+1 < len(args) {
				return args[i+1], true
			}
			return "", true
		}
	}
	return "", false
}

func argsBool(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

func baseConfig() *config {
	return &config{app: "/x", python: "/x/python3", dataDir: "/data"}
}

func TestShardedFirstFileBecomesItsFolder(t *testing.T) {
	cfg := baseConfig()
	cfg.modelDir = "/models/qwen4/UD-IQ2_XS/Qwen4-35B-A3B-UD-IQ2_XS-00001-of-00002.gguf"
	args, _ := setupArgs(cfg, 8080, "k")
	if got, ok := argsHave(args, "--custom-gguf"); !ok || got != "/models/qwen4/UD-IQ2_XS" {
		t.Fatalf("a model's first shard must become its folder: %v", args)
	}
	if _, ok := argsHave(args, "--gguf-dir"); ok {
		t.Fatalf("--gguf-dir must never be sent: %v", args)
	}
}

func TestSingleFileBecomesItsFolder(t *testing.T) {
	cfg := baseConfig()
	cfg.modelDir = "/models/inkling/Inkling-2-Mini-UD-Q2_K_XL.gguf"
	args, _ := setupArgs(cfg, 8080, "k")
	if got, ok := argsHave(args, "--custom-gguf"); !ok || got != "/models/inkling" {
		t.Fatalf("a single model file must become its folder: %v", args)
	}
}

func TestDirectoryIsPassedAsItIs(t *testing.T) {
	cfg := baseConfig()
	cfg.modelDir = "/models/qwen4/UD-IQ2_XS"
	args, _ := setupArgs(cfg, 8080, "k")
	if got, ok := argsHave(args, "--custom-gguf"); !ok || got != "/models/qwen4/UD-IQ2_XS" {
		t.Fatalf("a folder is passed as it is: %v", args)
	}
}

func TestFamilyAndModelAreNotSentWithCustomGGUF(t *testing.T) {
	// setup.py reads both from the GGUF header on the --custom-gguf path, and
	// invents the size name for a quantization it does not list, so a configured
	// value could only mismatch and be refused (setup.py:13792).
	cfg := baseConfig()
	cfg.modelDir = "/models/qwen4/UD-IQ2_XS/Qwen4-35B-A3B-UD-IQ2_XS-00001-of-00002.gguf"
	cfg.family = "qwen4"
	cfg.model = "UD-IQ2_XS"
	args, _ := setupArgs(cfg, 8080, "k")
	custom, ok := argsHave(args, "--custom-gguf")
	if !ok || custom != "/models/qwen4/UD-IQ2_XS" {
		t.Fatalf("--custom-gguf must be there: %v", args)
	}
	if _, ok := argsHave(args, "--family"); ok {
		t.Fatalf("--family must not be sent with --custom-gguf: %v", args)
	}
	if _, ok := argsHave(args, "--model"); ok {
		t.Fatalf("--model must not be sent with --custom-gguf: %v", args)
	}
}

func TestFamilyAndModelStillUsedWithoutAModelPath(t *testing.T) {
	// The fallback: a model named by options alone, with no parameters.model.
	cfg := baseConfig()
	cfg.family = "qwen4"
	cfg.model = "UD-IQ2_XS"
	args, _ := setupArgs(cfg, 8080, "k")
	if _, ok := argsHave(args, "--custom-gguf"); ok {
		t.Fatalf("no model path means no --custom-gguf: %v", args)
	}
	if f, ok := argsHave(args, "--family"); !ok || f != "qwen4" {
		t.Fatalf("the fallback must pass --family: %v", args)
	}
	if m, ok := argsHave(args, "--model"); !ok || m != "UD-IQ2_XS" {
		t.Fatalf("the fallback must pass --model: %v", args)
	}
}

func TestFamilyAndModelOmittedWhenNotGiven(t *testing.T) {
	cfg := baseConfig()
	cfg.modelDir = "/models/qwen4/UD-IQ2_XS"
	args, _ := setupArgs(cfg, 8080, "k")
	if _, ok := argsHave(args, "--family"); ok {
		t.Fatalf("no family configured, none may be sent: %v", args)
	}
	if _, ok := argsHave(args, "--model"); ok {
		t.Fatalf("no model configured, none may be sent: %v", args)
	}
}

func TestNoGgufDirEverAppears(t *testing.T) {
	for _, dir := range []string{
		"/models/inkling/Inkling-2-Mini-UD-Q2_K_XL.gguf",
		"/models/qwen4/UD-IQ2_XS/Qwen4-35B-A3B-UD-IQ2_XS-00001-of-00002.gguf",
		"/models/qwen4/UD-IQ2_XS",
	} {
		cfg := baseConfig()
		cfg.modelDir = dir
		args, _ := setupArgs(cfg, 8080, "k")
		if _, ok := argsHave(args, "--gguf-dir"); ok {
			t.Fatalf("--gguf-dir must never be sent, for %q: %v", dir, args)
		}
	}
}

func TestLoadConfigKeepsTheModelPath(t *testing.T) {
	opts := &pb.ModelOptions{
		Model:   "/models/inkling/Inkling-2-Mini-UD-Q2_K_XL.gguf",
		Options: []string{"app:/opt/polystrata"},
	}
	c, err := loadConfig(opts)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if c.modelDir != "/models/inkling/Inkling-2-Mini-UD-Q2_K_XL.gguf" {
		t.Fatalf("the model path must be kept as it is: %q", c.modelDir)
	}
	args, _ := setupArgs(c, 8080, "k")
	if got, ok := argsHave(args, "--custom-gguf"); !ok || got != "/models/inkling" {
		t.Fatalf("setup.py gets the folder: %v", args)
	}
}
func TestQwen4SwitchesReachSetup(t *testing.T) {
	cfg := baseConfig()
	cfg.modelDir = "/models/qwen4/UD-IQ2_XS"
	cfg.mtp = "off"
	cfg.basinKV = true
	cfg.vramReserve = 512
	cfg.drafter = "mtp"
	cfg.parallel = 2
	args, _ := setupArgs(cfg, 8080, "k")
	checks := map[string]string{"--mtp": "off", "--drafter": "mtp",
		"--vram-reserve-mib": "512", "--parallel": "2"}
	for flag, want := range checks {
		got, ok := argsHave(args, flag)
		if !ok || got != want {
			t.Fatalf("%s must carry %q: %v", flag, want, args)
		}
	}
	if !argsBool(args, "--basinkv") {
		t.Fatalf("--basinkv must be present: %v", args)
	}
}

func TestNoSwitchesAddNoFlag(t *testing.T) {
	cfg := baseConfig()
	cfg.modelDir = "/models/x"
	args, _ := setupArgs(cfg, 8080, "k")
	for _, flag := range []string{"--mtp", "--basinkv", "--vram-reserve-mib", "--drafter", "--parallel"} {
		if argsBool(args, flag) {
			t.Fatalf("%s must not be sent when it was not configured: %v", flag, args)
		}
	}
}

func TestTuningOptionsReachSetup(t *testing.T) {
	cases := map[string][2]string{
		"draft_vocab":                   {"--draft-vocab", "cjk"},
		"kv_streaming":                  {"--kv-streaming", "on"},
		"resident_budget_gib":           {"--resident-budget-gib", "12"},
		"low_ram":                       {"--low-ram", "resident"},
		"gpus":                          {"--gpus", "0,1"},
		"gpu_roles":                     {"--gpu-roles", "1=main,0=helper"},
		"layer_split":                   {"--layer-split", "18"},
		"replicas":                      {"--replicas", "2"},
		"experimental_speed_projection": {"--experimental-speed-projection", "on"},
		"basinkv_resident":              {"--basinkv-resident", "2048"},
		"basinkv_cap":                   {"--basinkv-cap", "16"},
		"basinkv_index":                 {"--basinkv-index", "sphere"},
		"basinkv_kv_quant":              {"--basinkv-kv-quant", "wht_int4"},
		"basinkv_alpha":                 {"--basinkv-alpha", "0.25"},
		"basinkv_beta":                  {"--basinkv-beta", "0"},
	}
	for option, want := range cases {
		cfg := &config{app: "/x", python: "/x/python3", modelDir: "/models", dataDir: "/data",
			passthrough: tuningPassthrough([]string{option + ":" + want[1]})}
		args, _ := setupArgs(cfg, 8080, "key")
		if !hasPair(args, want[0], want[1]) {
			t.Fatalf("%s:%s must reach setup.py as %s %s: %v", option, want[1], want[0], want[1], args)
		}
	}
}

func TestTuningFlagsWithoutValues(t *testing.T) {
	for _, option := range []string{"replica_profile", "no_remote_expert_opt"} {
		flag := "--" + strings.ReplaceAll(option, "_", "-")
		cfg := &config{app: "/x", python: "/x/python3", modelDir: "/models", dataDir: "/data",
			passthrough: tuningPassthrough([]string{option + ":on"})}
		args, _ := setupArgs(cfg, 8080, "key")
		if !hasFlag(args, flag) {
			t.Fatalf("%s must reach setup.py as %s: %v", option, flag, args)
		}
	}
}

func TestWarmStartTakesAnOptionalValue(t *testing.T) {
	bare := &config{app: "/x", python: "/x/python3", modelDir: "/models", dataDir: "/data",
		passthrough: tuningPassthrough([]string{"warm_start:on"})}
	args, _ := setupArgs(bare, 8080, "key")
	if !hasFlag(args, "--warm-start") {
		t.Fatalf("warm_start:on must ask for the bare switch: %v", args)
	}
	withFile := &config{app: "/x", python: "/x/python3", modelDir: "/models", dataDir: "/data",
		passthrough: tuningPassthrough([]string{"warm_start:/data/prompt.json"})}
	args, _ = setupArgs(withFile, 8080, "key")
	if !hasPair(args, "--warm-start", "/data/prompt.json") {
		t.Fatalf("a warm_start path must be passed on: %v", args)
	}
}

func TestNoTuningOptionsNoFlags(t *testing.T) {
	cfg := &config{app: "/x", python: "/x/python3", modelDir: "/models", dataDir: "/data"}
	args, _ := setupArgs(cfg, 8080, "key")
	for _, a := range args {
		if strings.HasPrefix(a, "--draft-vocab") || strings.HasPrefix(a, "--basinkv-") ||
			a == "--gpus" || a == "--warm-start" {
			t.Fatalf("no option named must add no tuning flag: %v", args)
		}
	}
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

func hasPair(args []string, flag, value string) bool {
	for i, a := range args {
		if a == flag && i+1 < len(args) && args[i+1] == value {
			return true
		}
	}
	return false
}

func TestBasinkvOptionForms(t *testing.T) {
	cases := map[string]bool{
		"basinkv":       true,
		"basinkv:on":    true,
		"basinkv:true":  true,
		"basinkv:1":     true,
		"basinkv:off":   false,
		"basinkv:false": false,
		"basinkv=yes":   true,
		"other:on":      false,
	}
	for opt, want := range cases {
		if got := boolOption([]string{opt}, "basinkv"); got != want {
			t.Fatalf("boolOption(%q) = %v, want %v", opt, got, want)
		}
	}
}

func TestLoadConfigReadsQwen4Options(t *testing.T) {
	opts := &pb.ModelOptions{
		Model: "/models/qwen4/UD-IQ2_XS/model-00001-of-00002.gguf",
		Options: []string{
			"app:/opt/polystrata",
			"family:qwen4",
			"size:UD-IQ2_XS",
			"mtp:off",
			"basinkv:on",
			"vram_reserve_mib:512",
			"drafter:dflash2",
			"parallel:3",
		},
	}
	c, err := loadConfig(opts)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if c.mtp != "off" || !c.basinKV || c.vramReserve != 512 || c.drafter != "dflash2" || c.parallel != 3 {
		t.Fatalf("the qwen4 switches must be read: %+v", c)
	}
	if c.modelDir != "/models/qwen4/UD-IQ2_XS/model-00001-of-00002.gguf" {
		t.Fatalf("the model path must be kept as it is: %q", c.modelDir)
	}
}

func TestMMProjIsRecordedNotPassed(t *testing.T) {
	cfg := baseConfig()
	cfg.modelDir = "/models/qwen4/UD-IQ2_XS"
	cfg.mmproj = "/models/qwen4/mmproj-BF16.gguf"
	args, _ := setupArgs(cfg, 8080, "k")
	for _, a := range args {
		if a == "--mmproj" {
			t.Fatalf("setup.py takes no --mmproj, so none may be invented: %v", args)
		}
	}
}

func TestStreamAsksForUsage(t *testing.T) {
	opts := &pb.PredictOptions{Messages: []*pb.Message{{Role: "user", Content: "hi"}}}
	raw, err := requestBody(opts, true, 0)
	if err != nil {
		t.Fatalf("requestBody: %v", err)
	}
	var b map[string]any
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	so, ok := b["stream_options"].(map[string]any)
	if !ok {
		t.Fatalf("a stream must ask for the usage trailer: %v", b)
	}
	if so["include_usage"] != true {
		t.Fatalf("include_usage must be true: %v", so)
	}
}

func TestNonStreamAsksForNoUsage(t *testing.T) {
	opts := &pb.PredictOptions{Messages: []*pb.Message{{Role: "user", Content: "hi"}}}
	raw, _ := requestBody(opts, false, 0)
	var b map[string]any
	if err := json.Unmarshal(raw, &b); err != nil {
		t.Fatalf("not JSON: %v", err)
	}
	if _, ok := b["stream_options"]; ok {
		t.Fatalf("a non-stream request needs no stream_options: %v", b)
	}
}

func TestUsageChunkIsRecognised(t *testing.T) {
	usageChunk := parse(t, `{"choices":[],"usage":{"prompt_tokens":24,"completion_tokens":30,"total_tokens":54}}`)
	if !usageChunk.hasUsage() {
		t.Fatal("a counts-only chunk must be recognised as the usage trailer")
	}
	if len(usageChunk.Choices) != 0 {
		t.Fatal("the usage trailer carries no choices")
	}
	r := usageChunk.usage()
	if r.Tokens != 30 || r.PromptTokens != 24 {
		t.Fatalf("the totals must be carried over: tokens %d prompt %d", r.Tokens, r.PromptTokens)
	}
	if len(r.ChatDeltas) != 0 || len(r.Message) != 0 {
		t.Fatal("a usage reply carries no text")
	}
}

func TestNormalChunkIsNotUsage(t *testing.T) {
	c := parse(t, `{"choices":[{"index":0,"delta":{"content":"hi"}}]}`)
	if c.hasUsage() {
		t.Fatal("a text chunk is not the usage trailer")
	}
}

func TestUsageCarriesTotalsNotDeltas(t *testing.T) {
	// LocalAI assigns (not adds) PromptTokens and Tokens from each Reply and
	// keeps the last, so the trailer must carry the whole request's totals: a
	// delta here would be reported as the total.
	last := parse(t, `{"choices":[],"usage":{"prompt_tokens":35,"completion_tokens":162,"total_tokens":197}}`)
	r := last.usage()
	if r.Tokens != 162 || r.PromptTokens != 35 {
		t.Fatalf("the trailer carries the totals: %d/%d", r.Tokens, r.PromptTokens)
	}
}

func loadConfigWith(t *testing.T, model string, options []string, env map[string]string) *config {
	t.Helper()
	for k, v := range env {
		t.Setenv(k, v)
	}
	opts := &pb.ModelOptions{Model: model, Options: options}
	c, err := loadConfig(opts)
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	return c
}

func TestExplicitDataDirWins(t *testing.T) {
	t.Setenv("LOCALAI_DATA_PATH", "/somewhere-else")
	c := loadConfigWith(t, "/models/x.gguf",
		[]string{"app:/opt/polystrata", "data_dir:/my/own"}, nil)
	if c.dataDir != "/my/own" {
		t.Fatalf("an explicit data_dir must win, got %q", c.dataDir)
	}
}

func TestDataDirFromLocalAIDataPath(t *testing.T) {
	root := t.TempDir()
	c := loadConfigWith(t, "/models/x.gguf", []string{"app:/opt/polystrata"},
		map[string]string{"LOCALAI_DATA_PATH": root})
	want := filepath.Join(root, "polystrata-data")
	if c.dataDir != want {
		t.Fatalf("LOCALAI_DATA_PATH must be the root: got %q, want %q", c.dataDir, want)
	}
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Fatalf("the chosen folder must have been made: %v", err)
	}
}

func TestDataDirDefaultsUnderDataRoot(t *testing.T) {
	// The root itself is LocalAI's data folder; /data is that folder in its
	// container, which a test cannot write, so the root is faked and the
	// constant is checked separately below.
	root := t.TempDir()
	t.Setenv("LOCALAI_DATA_PATH", root)
	c := loadConfigWith(t, "/models/x.gguf", []string{"app:/opt/polystrata"}, nil)
	if c.dataDir != filepath.Join(root, "polystrata-data") {
		t.Fatalf("the folder under the root must be used, got %q", c.dataDir)
	}
}

func TestDefaultDataRootIsLocalAIsDataFolder(t *testing.T) {
	// The literal, so a change to it is deliberate: LocalAI's DataPath defaults
	// to basepath/data and basepath is / in the container.
	if got := defaultDataRoot(); got != "/data" {
		t.Fatalf("the default data root must be LocalAI's /data, got %q", got)
	}
}

func TestUnwritableDataDirFallsBack(t *testing.T) {
	// A path under a file cannot be created, so the check fails and the old
	// fallback is used; the folder is named so the reason is in the log line.
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := loadConfigWith(t, "/models/x.gguf", []string{"app:/opt/polystrata"},
		map[string]string{"LOCALAI_DATA_PATH": file})
	if c.dataDir != "/opt/polystrata/PolyStrata-data" {
		t.Fatalf("an unwritable root must fall back to the app tree, got %q", c.dataDir)
	}
}
