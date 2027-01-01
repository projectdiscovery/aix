package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type streamTransport func(*http.Request) (*http.Response, error)

func (f streamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestStreamingCLI(t *testing.T) {
	if mode := os.Getenv("AIX_TEST_STREAM_MODE"); mode != "" {
		http.DefaultTransport = streamTransport(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodPost || req.URL.String() != "http://localhost:11434/api/generate" {
				t.Fatalf("unexpected request: %s %s", req.Method, req.URL)
			}
			body := "{\"response\":\"partial response\",\"done\":false}\n"
			switch mode {
			case "success":
				body += "{\"response\":\" finished\",\"done\":true}\n"
			case "generation error":
				body += "{\"error\":\"model generation failed\"}\n"
			case "invalid response":
				body += "invalid json\n"
			case "request failure":
				return nil, errors.New("cannot reach model server")
			default:
				t.Fatalf("unknown test mode %q", mode)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/x-ndjson"}},
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}, nil
		})
		// Explicit options avoid update checks, terminal probing and loading
		// a user's saved provider credentials. All HTTP is intercepted above.
		os.Args = []string{"aix", "-provider", "ollama", "-m", "test", "-s", "-duc", "-nm", "-nc", "-ak", "unused-test-key"}
		main()
		return
	}

	for _, tc := range []struct {
		mode     string
		wantText string
		wantCode int
	}{
		{mode: "success", wantText: "partial response finished"},
		{mode: "generation error", wantText: "model generation failed", wantCode: 1},
		{mode: "invalid response", wantText: "failed to decode streaming response", wantCode: 1},
		{mode: "request failure", wantText: "cannot reach model server", wantCode: 1},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStreamingCLI$")
			cmd.Env = append(os.Environ(), "AIX_TEST_STREAM_MODE="+tc.mode)
			cmd.Stdin = strings.NewReader("test prompt")
			output, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("streaming command did not exit: %s", output)
			}
			code := 0
			if err != nil {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) {
					t.Fatal(err)
				}
				code = exitErr.ExitCode()
			}
			if code != tc.wantCode {
				t.Errorf("exit code = %d, want %d; output: %s", code, tc.wantCode, output)
			}
			if !strings.Contains(string(output), tc.wantText) {
				t.Errorf("output missing %q: %s", tc.wantText, output)
			}
		})
	}
}

func TestJsonlCLI(t *testing.T) {
	if mode := os.Getenv("AIX_TEST_JSONL_MODE"); mode != "" {
		http.DefaultTransport = streamTransport(func(req *http.Request) (*http.Response, error) {
			if req.Method != http.MethodPost || req.URL.String() != "http://localhost:11434/api/generate" {
				t.Fatalf("unexpected request: %s %s", req.Method, req.URL)
			}
			body := "{\"response\":\"hello from model\",\"done\":true}\n"
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
				Request:    req,
			}, nil
		})
		args := []string{"aix", "-provider", "ollama", "-m", "test", "-silent", "-duc", "-nm", "-nc", "-ak", "unused-test-key"}
		switch mode {
		case "jsonl":
			args = append(args, "-j")
		case "jsonl-output":
			args = append(args, "-j", "-o", os.Getenv("AIX_TEST_OUTPUT_FILE"))
		case "default":
		default:
			t.Fatalf("unknown test mode %q", mode)
		}
		os.Args = args
		main()
		os.Exit(0)
	}

	t.Run("jsonl without output file", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestJsonlCLI$")
		cmd.Env = append(os.Environ(), "AIX_TEST_JSONL_MODE=jsonl")
		cmd.Stdin = strings.NewReader("test prompt")
		stdout, err := cmd.Output()
		if err != nil {
			t.Fatalf("command failed: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(stdout)), "\n")
		if len(lines) != 1 {
			t.Fatalf("expected 1 JSONL line on stdout, got %d:\n%s", len(lines), string(stdout))
		}
		var got map[string]string
		if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
			t.Fatalf("stdout is not valid JSON: %v\noutput: %s", err, string(stdout))
		}
		if got["completion"] != "hello from model" {
			t.Errorf("completion = %q, want %q", got["completion"], "hello from model")
		}
	})

	t.Run("jsonl with output file", func(t *testing.T) {
		outFile := filepath.Join(t.TempDir(), "out.jsonl")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestJsonlCLI$")
		cmd.Env = append(os.Environ(), "AIX_TEST_JSONL_MODE=jsonl-output", "AIX_TEST_OUTPUT_FILE="+outFile)
		cmd.Stdin = strings.NewReader("test prompt")
		stdout, err := cmd.Output()
		if err != nil {
			t.Fatalf("command failed: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(stdout)), "\n")
		if len(lines) != 1 {
			t.Fatalf("expected 1 JSONL line on stdout, got %d:\n%s", len(lines), string(stdout))
		}
		data, err := os.ReadFile(outFile)
		if err != nil {
			t.Fatalf("failed to read output file: %v", err)
		}
		var got map[string]string
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("output file is not valid JSON: %v\ncontent: %s", err, string(data))
		}
		if got["completion"] != "hello from model" {
			t.Errorf("file completion = %q, want %q", got["completion"], "hello from model")
		}
	})

	t.Run("default without jsonl", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestJsonlCLI$")
		cmd.Env = append(os.Environ(), "AIX_TEST_JSONL_MODE=default")
		cmd.Stdin = strings.NewReader("test prompt")
		stdout, err := cmd.Output()
		if err != nil {
			t.Fatalf("command failed: %v", err)
		}
		if got := strings.TrimSpace(string(stdout)); got != "hello from model" {
			t.Errorf("stdout = %q, want %q", got, "hello from model")
		}
	})
}
