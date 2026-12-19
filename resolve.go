package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

// httpTimeout bounds the wait for response headers and then the wait of each read of the
// body for data: a total timeout would also cut off slow or large downloads that are still
// progressing. It is a variable for tests.
var httpTimeout = 30 * time.Second

// httpClient uses http.DefaultTransport as it is when a request is made, which another
// package may have replaced; the timeouts do not depend on it.
var httpClient = &http.Client{}

// errHTTPStalled ends a request that received nothing for httpTimeout.
var errHTTPStalled = errors.New("download stalled")

// stallTimer cancels a request with errHTTPStalled when a wait for data lasts httpTimeout.
// It only cancels while a wait is in progress: once stop returns, a timer that fires late
// no longer cancels. Data that arrives as the deadline passes may still end the request:
// the read that returns it succeeds, and the next one reports the stall.
type stallTimer struct {
	mu       sync.Mutex
	waiting  bool
	deadline time.Time
	timer    *time.Timer
	cancel   context.CancelCauseFunc
}

func newStallTimer(cancel context.CancelCauseFunc) *stallTimer {
	t := &stallTimer{cancel: cancel}
	t.timer = time.AfterFunc(time.Hour, func() {
		t.mu.Lock()
		defer t.mu.Unlock()

		// A callback of an earlier wait may run late, during a later one: it only cancels
		// once the deadline of the current wait has passed.
		if t.waiting && !time.Now().Before(t.deadline) {
			t.cancel(errHTTPStalled)
		}
	})
	t.timer.Stop()
	return t
}

func (t *stallTimer) start() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.waiting = true
	t.deadline = time.Now().Add(httpTimeout)
	t.timer.Reset(httpTimeout)
}

func (t *stallTimer) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.waiting = false
	t.timer.Stop()
}

// idleBody cancels its request when a read waits for data for httpTimeout. The timer only
// runs while a read is blocked, so time the handler spends between reads does not count.
type idleBody struct {
	io.ReadCloser
	ctx    context.Context
	timer  *stallTimer
	cancel context.CancelCauseFunc
}

func (b *idleBody) Read(p []byte) (int, error) {
	b.timer.start()
	n, err := b.ReadCloser.Read(p)
	b.timer.stop()

	if err != nil && context.Cause(b.ctx) == errHTTPStalled {
		err = fmt.Errorf("%w: no data received for %s", errHTTPStalled, httpTimeout)
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.timer.stop()
	err := b.ReadCloser.Close()
	b.cancel(nil)
	return err
}

// stdinUse is the context key of the arg a Parse has handed stdin to, if any.
type stdinUse struct{}

// stdinTakenError is the error for a second - read from stdin, by the arg named by or
// another one.
type stdinTakenError struct {
	by    string
	other bool
	typed bool // the arg holding stdin was given - on the command line
}

func (err *stdinTakenError) Error() string {
	if !err.other {
		return "stdin (-) can only be given once"
	}
	return fmt.Sprintf("stdin (-) is already read by %q", err.by)
}

// fileURIPath returns the local path of a file URI path for the operating system goos. On
// Windows, file:///C:/x.txt has the path /C:/x.txt, which needs its leading slash removed.
func fileURIPath(p, goos string) string {
	if goos != "windows" {
		return p
	}

	if len(p) >= 3 && p[0] == '/' && p[2] == ':' && unicode.IsLetter(rune(p[1])) {
		p = p[1:]
	}

	return strings.ReplaceAll(p, "/", `\`)
}

// lookupValue returns the value of s, and whether it was read from somewhere rather than
// typed: by Lookup, unless it returned ErrTyped, or from a file.
func (c *Command) lookupValue(ctx context.Context, arg *Arg, s string) (string, bool, error) {
	if c.Lookup != nil {
		value, ok, err := c.Lookup(ctx, arg, s)
		if ok && err == ErrTyped {
			return value, false, nil
		}

		if err != nil {
			return "", false, err
		}

		if ok {
			return value, true, nil
		}
	}

	if !arg.AtFile {
		return s, false, nil
	}

	p, ok := strings.CutPrefix(s, "@")
	if !ok {
		return s, false, nil
	}

	if strings.HasPrefix(p, "@") {
		return p, false, nil
	}

	if p == "" {
		return "", false, InvalidValue(errors.New("empty file reference"))
	}

	// A directory, or a path that cannot name a file, is invalid input, as for an
	// io.Reader; other read errors are failures. A directory is found by its mode, as its
	// read error differs between systems.
	if info, err := os.Stat(p); err == nil && info.IsDir() {
		return "", false, InvalidValue(fmt.Errorf("%s is a directory", p))
	}

	body, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, syscall.EISDIR) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ENAMETOOLONG) || invalidPathError(err) {
			return "", false, InvalidValue(err)
		}
		return "", false, err
	}

	// Files usually end with a newline, which only a free-form string value can keep: other
	// types, choices and validated values such as paths would reject it.
	value := string(body)
	if strings.TrimPrefix(arg.Type, "[]") != "string" || len(arg.Choices) != 0 || arg.Validate != nil {
		if trimmed, ok := strings.CutSuffix(value, "\r\n"); ok {
			value = trimmed
		} else {
			value = strings.TrimSuffix(value, "\n")
		}
	}

	return value, true, nil
}

func (c *Command) openReader(ctx context.Context, arg *Arg, s string) (io.Reader, error) {
	if c.Open != nil {
		r, ok, err := c.Open(ctx, arg, s)
		if err != nil {
			return nil, err
		}

		if ok {
			if closer, ok := r.(io.Closer); ok {
				c.opened = append(c.opened, closer.Close)
			}

			return r, nil
		}
	}

	if s == "-" {
		// Each - would get the same stdin, all of it read through the first, also when one
		// is a default.
		if by, _ := ctx.Value(stdinUse{}).(**Arg); by != nil {
			if *by != nil {
				return nil, InvalidValue(&stdinTakenError{(*by).Name, *by != arg, (*by).set})
			}
			*by = arg
		}

		return Stdin(ctx), nil
	}

	if u, err := url.Parse(s); err == nil && u.Scheme != "" {
		switch u.Scheme {
		case "http", "https":
			reqCtx, cancel := context.WithCancelCause(ctx)

			req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, s, nil)
			if err != nil {
				cancel(nil)
				return nil, InvalidValue(fmt.Errorf("build GET %q: %w", s, err))
			}

			// The timer bounds the wait for the response headers, then each read of the body.
			timer := newStallTimer(cancel)
			timer.start()

			resp, err := httpClient.Do(req)
			timer.stop()

			// The timer may have fired as the headers arrived: the request is canceled then.
			if err == nil && context.Cause(reqCtx) == errHTTPStalled {
				resp.Body.Close()
				err = reqCtx.Err()
			}

			if err != nil {
				if context.Cause(reqCtx) == errHTTPStalled {
					err = fmt.Errorf("%w: no response received for %s", errHTTPStalled, httpTimeout)
				}
				cancel(nil)
				return nil, fmt.Errorf("GET %q: %w", s, err)
			}

			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				resp.Body.Close()
				cancel(nil)
				return nil, fmt.Errorf("GET %q: unexpected status %s", s, resp.Status)
			}

			body := &idleBody{ReadCloser: resp.Body, ctx: reqCtx, timer: timer, cancel: cancel}
			c.opened = append(c.opened, body.Close)
			return body, nil
		case "file":
			if u.Opaque != "" {
				return nil, InvalidValue(fmt.Errorf("file URI %q must be of the form file:///path", s))
			}
			path := fileURIPath(u.Path, runtime.GOOS)

			if path == "" {
				return nil, InvalidValue(fmt.Errorf("empty file URI %q", s))
			}
			if u.Host != "" && u.Host != "localhost" {
				return nil, InvalidValue(fmt.Errorf("unsupported file URI host %q", u.Host))
			}
			// A ? or # in a file name must be escaped: unescaped, it would cut the path.
			if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
				return nil, InvalidValue(fmt.Errorf("file URI %q has a query or fragment: escape ? as %%3F and # as %%23", s))
			}

			return c.openFile(path)
		}
	}

	return c.openFile(s)
}

// openFile opens the file at path for reading, closed when the command is done. A path
// that cannot name a file, as PathValidate holds, and a directory are invalid input.
func (c *Command) openFile(path string) (io.Reader, error) {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ENAMETOOLONG) || invalidPathError(err) {
			return nil, InvalidValue(err)
		}
		return nil, err
	}

	// On unix a directory opens, and only its first read would fail.
	if info, err := file.Stat(); err == nil && info.IsDir() {
		file.Close()
		return nil, InvalidValue(fmt.Errorf("%s is a directory", path))
	}

	c.opened = append(c.opened, file.Close)
	return file, nil
}
