package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// process is one PolyStrata server started for one load.
type process struct {
	cmd    *exec.Cmd
	port   int
	apiKey string
	client *http.Client

	mu       sync.Mutex
	done     bool
	busyFlag bool
	// exited is closed once cmd.Wait returns, so a zombie that still answers
	// signal 0 is not mistaken for a running server.
	exited chan struct{}
	err    error
}

// startProcess starts PolyStrata's server on a free loopback port and waits
// until it answers /health.
func startProcess(cfg *config, progress func(float64, string)) (*process, error) {
	port, err := freePort()
	if err != nil {
		return nil, fmt.Errorf("polystrata: no free loopback port: %w", err)
	}
	key, err := apiKey()
	if err != nil {
		return nil, err
	}

	args, err := setupArgs(cfg, port, key)
	if err != nil {
		return nil, err
	}
	setup := filepath.Join(cfg.app, "terminal", "setup.py")
	if _, err := os.Stat(setup); err != nil {
		return nil, fmt.Errorf("polystrata: %s is not a PolyStrata tree (%w)", cfg.app, err)
	}

	cmd := exec.Command(cfg.python, append([]string{setup}, args...)...)
	cmd.Dir = filepath.Join(cfg.app, "terminal")
	cmd.Env = append(os.Environ(),
		// setup.py replaces itself with the server, so the process this
		// backend started is the server and one SIGTERM reaches it.
		"STRATA_EXECV=1",
		"PYTHONUNBUFFERED=1",
		"HOME="+cfg.dataDir+"/home",
	)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("polystrata: start %s: %w", cfg.python, err)
	}

	if progress != nil {
		progress(0.05, "starting the PolyStrata server")
	}
	p := &process{cmd: cmd, port: port, apiKey: key, client: &http.Client{Timeout: 0}, exited: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		close(p.exited)
	}()
	if err := p.waitReady(cfg.readyTimeout, progress); err != nil {
		p.stop()
		return nil, err
	}
	return p, nil
}

// setupArgs is the command line setup.py takes. The flags the model config
// names are passed through; setup.py accepts its own recommended answers for
// the rest, so a folder of GGUF files alone is enough to name the model.
func setupArgs(cfg *config, port int, key string) ([]string, error) {
	args := []string{
		"--data-dir", cfg.dataDir,
		"--models-dir", filepath.Join(cfg.dataDir, "models"),
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--api-key", key,
		"--no-browser",
		"--yes",
	}
	if dir := ggufDir(cfg.modelDir); dir != "" {
		args = append(args, "--gguf-dir", dir)
	}
	if cfg.family != "" {
		args = append(args, "--family", cfg.family)
	}
	if cfg.model != "" {
		args = append(args, "--model", cfg.model)
	}
	if cfg.context > 0 {
		args = append(args, "--context", strconv.Itoa(cfg.context))
	}
	if cfg.kv != "" {
		args = append(args, "--kv", cfg.kv)
	}
	if cfg.vision != "" {
		args = append(args, "--vision", cfg.vision)
	}
	if cfg.gpu != "" {
		args = append(args, "--gpu", cfg.gpu)
	}
	if cfg.smallCard != "" {
		args = append(args, "--inkling-small-card", cfg.smallCard)
	}
	if cfg.visionTokens > 0 {
		args = append(args, "--vision-tokens", strconv.Itoa(cfg.visionTokens))
	}
	if cfg.ropeScaling != "" {
		args = append(args, "--rope-scaling", cfg.ropeScaling)
	}
	if cfg.ropeScale > 0 {
		args = append(args, "--rope-scale", strconv.FormatFloat(cfg.ropeScale, 'f', -1, 32))
	}
	return args, nil
}

// ggufDir is the folder --gguf-dir takes: setup.py reads it as a directory
// and names the shards inside it, so a single .gguf file becomes its parent.
func ggufDir(modelDir string) string {
	if modelDir == "" {
		return ""
	}
	info, err := os.Stat(modelDir)
	if err == nil && !info.IsDir() {
		return filepath.Dir(modelDir)
	}
	return modelDir
}

// waitReady polls /health until the server answers or the budget runs out.
func (p *process) waitReady(seconds int, progress func(float64, string)) error {
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	url := fmt.Sprintf("http://127.0.0.1:%d/health", p.port)
	start := time.Now()
	for time.Now().Before(deadline) {
		if progress != nil {
			// the fraction only ever grows, which is what LocalAI reads as
			// "still working" while it polls LoadProgress
			frac := 0.1 + 0.85*(1-math.Exp(-time.Since(start).Seconds()/120))
			progress(frac, "loading the model")
		}
		if !p.alive() {
			return errors.New("polystrata: setup.py exited before the server answered; the log above says why")
		}
		resp, err := p.client.Get(url)
		if err == nil {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK && bytes.Contains(body, []byte("\"loaded\": true")) {
				return nil
			}
			if resp.StatusCode == http.StatusOK && bytes.Contains(body, []byte("\"loaded\":true")) {
				return nil
			}
		}
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("polystrata: the server did not answer /health within %d s", seconds)
}

func (p *process) alive() bool {
	p.mu.Lock()
	done := p.done
	p.mu.Unlock()
	if done {
		return false
	}
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

func (p *process) busy() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.busyFlag
}

// stop asks the server to leave, then insists.
func (p *process) stop() {
	p.mu.Lock()
	if p.done {
		p.mu.Unlock()
		return
	}
	p.done = true
	cmd := p.cmd
	p.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-p.exited:
	case <-time.After(120 * time.Second):
		logf("the server did not stop within 120 s; killing it")
		_ = cmd.Process.Kill()
		<-p.exited
	}
}

func (p *process) postJSON(ctx context.Context, path string, body []byte, out any) error {
	req, err := p.request(ctx, path, body)
	if err != nil {
		return err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("polystrata: %s: %w", path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("polystrata: %s answered %d: %s", path, resp.StatusCode, truncate(raw, 500))
	}
	return json.Unmarshal(raw, out)
}

// postStream reads the server's server-sent events and calls emit per chunk.
func (p *process) postStream(ctx context.Context, path string, body []byte, emit func(*completion) error) error {
	p.mu.Lock()
	p.busyFlag = true
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.busyFlag = false
		p.mu.Unlock()
	}()

	req, err := p.request(ctx, path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("polystrata: %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("polystrata: %s answered %d: %s", path, resp.StatusCode, truncate(raw, 500))
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		var c completion
		if err := json.Unmarshal([]byte(payload), &c); err != nil {
			continue
		}
		if err := emit(&c); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (p *process) request(ctx context.Context, path string, body []byte) (*http.Request, error) {
	url := fmt.Sprintf("http://127.0.0.1:%d%s", p.port, path)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	return req, nil
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

func apiKey() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("polystrata: no random key: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func truncate(b []byte, n int) string {
	if len(b) <= n {
		return string(b)
	}
	return string(b[:n]) + "..."
}
