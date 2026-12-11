package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	pb "polystrata-backend/pb"
)

// config is what LoadModel learns from the model file and the model's options.
type config struct {
	// app is the PolyStrata tree (the folder holding terminal/ and the venv).
	app string
	// python is the interpreter that runs setup.py and the server.
	python string
	// modelDir is the folder of GGUF files, or a single .gguf file.
	modelDir string
	// family and model name a size: "inkling" + "UD-Q2_K_XL".
	family string
	model  string
	// context, kv, vision, gpu, smallCard, visionTokens and the rope settings
	// reach setup.py as they are.
	context      int
	kv           string
	vision       string
	gpu          string
	smallCard    string
	visionTokens int
	// ropeScaling is none, linear or yarn; ropeScale is the extension factor.
	ropeScaling string
	ropeScale   float64
	// mtp, drafter, parallel and vramReserve are the qwen4-era switches; basinkv
	// is a flag of its own.
	mtp         string
	basinKV     bool
	vramReserve int
	drafter     string
	parallel    int
	// mmproj is LocalAI's image reader for this model; see mmprojNote.
	mmproj string
	// limitImages is how many pictures one request may carry: 0 or less is no limit.
	limitImages int
	// port is where the PolyStrata server listens on the loopback.
	port int
	// apiKey is what the backend sends to it. Generated per load.
	apiKey string
	// dataDir holds PolyStrata's models and run configs.
	dataDir string
	// passthrough holds setup.py's own tuning flags the model named, as
	// ("--flag", "value") pairs in the order they are appended. This backend
	// does not interpret them: setup.py validates each one.
	passthrough [][2]string
	// ctxSize is what LocalAI asked for; setup.py's --context wins when set.
	ctxSize int
	// readyTimeout bounds how long LoadModel waits for /health.
	readyTimeout int
}

func (c *config) validate() error {
	if c.app == "" {
		// the backend package carries the PolyStrata tree beside the binary
		if exe, err := os.Executable(); err == nil {
			beside := filepath.Join(filepath.Dir(exe), "app")
			if _, err := os.Stat(filepath.Join(beside, "terminal", "setup.py")); err == nil {
				c.app = beside
			}
		}
	}
	if c.app == "" {
		return errors.New("polystrata: the app option is required (the PolyStrata tree)")
	}
	if c.python == "" {
		c.python = defaultPython()
	}
	if c.modelDir == "" {
		return errors.New("polystrata: the model option must name a folder of GGUF files or a .gguf file")
	}
	if c.dataDir == "" {
		candidate := filepath.Join(defaultDataRoot(), "polystrata-data")
		if writableDir(candidate) {
			c.dataDir = candidate
		} else {
			// The app tree is replaced whole on an image upgrade, so this place
			// loses the prepared packs; it is only the last resort.
			c.dataDir = c.app + "/PolyStrata-data"
			logf("data_dir %s is not writable; falling back to %s, which an image upgrade replaces",
				candidate, c.dataDir)
		}
	}
	if c.port == 0 {
		c.port = 0
	}
	return nil
}

// defaultDataRoot is where LocalAI keeps its data: LOCALAI_DATA_PATH when set,
// else its own default, basepath/data with basepath / in the container.
func defaultDataRoot() string {
	if root := strings.TrimSpace(os.Getenv("LOCALAI_DATA_PATH")); root != "" {
		return root
	}
	return "/data"
}

// writableDir reports whether the folder can be written: it makes it, and that
// is the same permission check a write would do.
func writableDir(dir string) bool {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	probe, err := os.CreateTemp(dir, ".write-probe-")
	if err != nil {
		return false
	}
	name := probe.Name()
	probe.Close()
	os.Remove(name)
	return true
}

// defaultPython is the interpreter that runs setup.py: the one this backend
// package carries beside its own binary, else the system python3.
func defaultPython() string {
	exe, err := os.Executable()
	if err == nil {
		carried := filepath.Join(filepath.Dir(exe), "python", "bin", "python3")
		if _, statErr := os.Stat(carried); statErr == nil {
			return carried
		}
	}
	return "python3"
}

// optionValue reads "key:value" and "key=value" out of the model's option list.
func optionValue(options []string, keys ...string) string {
	for _, o := range options {
		k, v, ok := strings.Cut(o, ":")
		if !ok {
			k, v, ok = strings.Cut(o, "=")
		}
		if !ok {
			continue
		}
		for _, want := range keys {
			if strings.EqualFold(strings.TrimSpace(k), want) {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

// boolOption reads a switch that may be written with or without a value:
// "basinkv", "basinkv:on" and "basinkv:true" are all true.
func boolOption(options []string, key string) bool {
	for _, o := range options {
		k, v, ok := strings.Cut(o, ":")
		if !ok {
			k, v, ok = strings.Cut(o, "=")
		}
		if !strings.EqualFold(strings.TrimSpace(k), key) {
			continue
		}
		if !ok || strings.TrimSpace(v) == "" {
			return true
		}
		if b, ok := parseBool(v); ok {
			return b
		}
	}
	return false
}

func intOption(options []string, keys ...string) int {
	if v := optionValue(options, keys...); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return 0
}

// tuningOptions are setup.py's own tuning flags, which this backend passes on
// unchanged instead of interpreting: a model names one and setup.py validates
// the value. The option is written with underscores, the flag with dashes.
var tuningOptions = []string{
	"draft-vocab", "kv-streaming", "resident-budget-gib", "low-ram",
	"gpus", "gpu-roles", "layer-split", "replicas",
	"experimental-speed-projection",
	"basinkv-resident", "basinkv-cap", "basinkv-index", "basinkv-kv-quant",
	"basinkv-alpha", "basinkv-beta",
}

// tuningFlags are the tuning options that take no value: naming one turns it on.
var tuningFlags = []string{"replica-profile", "no-remote-expert-opt"}

// warmStartOption is the one tuning flag with an optional value: "on" asks for
// the bare switch, anything else is the file setup.py takes.
const warmStartOption = "warm-start"

// tuningPassthrough reads the tuning flags the model named. A value written for
// a flag that takes none is left to setup.py to refuse, so a typo shows up as
// setup.py's own error instead of being dropped here.
func tuningPassthrough(options []string) [][2]string {
	out := make([][2]string, 0, len(tuningOptions)+len(tuningFlags)+1)
	if v := optionValue(options, strings.ReplaceAll(warmStartOption, "-", "_")); v != "" {
		if b, ok := parseBool(v); ok && b {
			out = append(out, [2]string{"--" + warmStartOption, ""})
		} else {
			out = append(out, [2]string{"--" + warmStartOption, v})
		}
	}
	for _, name := range tuningOptions {
		if v := optionValue(options, strings.ReplaceAll(name, "-", "_")); v != "" {
			out = append(out, [2]string{"--" + name, v})
		}
	}
	for _, name := range tuningFlags {
		if boolOption(options, strings.ReplaceAll(name, "-", "_")) {
			out = append(out, [2]string{"--" + name, ""})
		}
	}
	return out
}

// loadConfig reads a LocalAI ModelOptions into a config. The model's options
// carry the PolyStrata settings; the model field carries the files.
func loadConfig(opts *pb.ModelOptions) (*config, error) {
	options := opts.GetOptions()
	c := &config{
		app:          optionValue(options, "app", "polystrata_root", "strata_root"),
		python:       optionValue(options, "python"),
		modelDir:     optionValue(options, "model_path", "gguf_dir", "model_dir"),
		family:       optionValue(options, "family"),
		model:        optionValue(options, "size", "quant"),
		kv:           optionValue(options, "kv"),
		vision:       optionValue(options, "vision"),
		gpu:          optionValue(options, "gpu"),
		smallCard:    optionValue(options, "inkling_small_card", "small_card"),
		visionTokens: intOption(options, "vision_tokens"),
		dataDir:      optionValue(options, "data_dir"),
		port:         intOption(options, "port"),
		readyTimeout: intOption(options, "ready_timeout"),
		context:      intOption(options, "context"),
		limitImages:  int(opts.GetLimitImagePerPrompt()),
		ropeScaling:  strings.TrimSpace(opts.GetRopeScaling()),
		ropeScale:    float64(opts.GetRopeFreqScale()),
		mtp:          strings.ToLower(optionValue(options, "mtp")),
		basinKV:      boolOption(options, "basinkv"),
		vramReserve:  intOption(options, "vram_reserve_mib"),
		drafter:      strings.ToLower(optionValue(options, "drafter")),
		parallel:     intOption(options, "parallel"),
		mmproj:       strings.TrimSpace(opts.GetMMProj()),
		passthrough:  tuningPassthrough(options),
	}
	if c.modelDir == "" {
		// LocalAI's own fields name the files when the options do not.
		c.modelDir = firstNonEmpty(opts.GetModelFile(), opts.GetModelPath(), opts.GetModel())
	}
	if c.context == 0 {
		c.context = int(opts.GetContextSize())
	}
	c.ctxSize = int(opts.GetContextSize())
	if c.readyTimeout == 0 {
		c.readyTimeout = 1800
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// describe is the one line LoadModel logs, so a run says what it started.
func (c *config) describe() string {
	parts := []string{"app " + c.app, "files " + c.modelDir}
	if c.family != "" {
		parts = append(parts, "family "+c.family)
	}
	if c.model != "" {
		parts = append(parts, "size "+c.model)
	}
	if c.context > 0 {
		parts = append(parts, fmt.Sprintf("context %d", c.context))
	}
	if c.kv != "" {
		parts = append(parts, "kv "+c.kv)
	}
	return strings.Join(parts, ", ")
}
