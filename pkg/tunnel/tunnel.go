// Package tunnel manages an ephemeral Cloudflare Quick Tunnel (trycloudflare.com)
// to expose a local Web UI server over HTTPS for remote access.
package tunnel

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

var tryCloudflareRe = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

// Tunnel represents a running cloudflared quick-tunnel process.
type Tunnel struct {
	url    string
	cmd    *exec.Cmd
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

// Start launches `cloudflared tunnel --no-autoupdate --url <localURL>` and waits
// up to 20 seconds for the public trycloudflare.com URL to appear.
func Start(parent context.Context, localURL string) (*Tunnel, error) {
	binPath, err := exec.LookPath("cloudflared")
	if err != nil {
		return nil, errors.New("cloudflared binary not found in PATH (install via `brew install cloudflared` or https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads/)")
	}

	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, binPath, "tunnel", "--no-autoupdate", "--url", localURL)

	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("tunnel stderr pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("tunnel stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start cloudflared: %w", err)
	}

	done := make(chan struct{})
	urlCh := make(chan string, 1)

	scan := func(r io.Reader) {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			if m := tryCloudflareRe.FindString(sc.Text()); m != "" {
				select {
				case urlCh <- m:
				default:
				}
			}
		}
	}
	go scan(stderr)
	go scan(stdout)
	go func() {
		_ = cmd.Wait()
		close(done)
	}()

	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()

	select {
	case publicURL := <-urlCh:
		return &Tunnel{
			url:    publicURL,
			cmd:    cmd,
			cancel: cancel,
			done:   done,
		}, nil
	case <-done:
		cancel()
		return nil, errors.New("cloudflared exited before publishing a tunnel URL")
	case <-timer.C:
		cancel()
		<-done
		return nil, errors.New("timed out waiting for cloudflared tunnel URL")
	case <-parent.Done():
		cancel()
		<-done
		return nil, parent.Err()
	}
}

// StartWithToken launches a persistent named Cloudflare Tunnel using a Zero Trust tunnel token
// (`cloudflared tunnel --no-autoupdate run --token <token>`).
func StartWithToken(parent context.Context, tunnelToken, publicURL string) (*Tunnel, error) {
	tunnelToken = strings.TrimSpace(tunnelToken)
	if tunnelToken == "" {
		return nil, errors.New("tunnel token is empty")
	}
	binPath, err := exec.LookPath("cloudflared")
	if err != nil {
		return nil, errors.New("cloudflared binary not found in PATH (install via `brew install cloudflared` or https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads/)")
	}

	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, binPath, "tunnel", "--no-autoupdate", "run", "--token", tunnelToken)

	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("tunnel stderr pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, fmt.Errorf("tunnel stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, fmt.Errorf("start cloudflared: %w", err)
	}

	done := make(chan struct{})
	readyCh := make(chan struct{}, 1)

	scan := func(r io.Reader) {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			line := sc.Text()
			if strings.Contains(line, "Registered tunnel connection") || strings.Contains(line, "connIndex=") {
				select {
				case readyCh <- struct{}{}:
				default:
				}
			}
		}
	}
	go scan(stderr)
	go scan(stdout)
	go func() {
		_ = cmd.Wait()
		close(done)
	}()

	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()

	displayURL := strings.TrimSpace(publicURL)
	if displayURL == "" {
		displayURL = "Named Cloudflare Tunnel (connected)"
	}

	select {
	case <-readyCh:
		return &Tunnel{
			url:    displayURL,
			cmd:    cmd,
			cancel: cancel,
			done:   done,
		}, nil
	case <-done:
		cancel()
		return nil, errors.New("cloudflared exited before registering tunnel connection (check your tunnel token)")
	case <-timer.C:
		cancel()
		<-done
		return nil, errors.New("timed out waiting for named Cloudflare Tunnel connection")
	case <-parent.Done():
		cancel()
		<-done
		return nil, parent.Err()
	}
}

// URL returns the public https://*.trycloudflare.com URL.
func (t *Tunnel) URL() string {
	if t == nil {
		return ""
	}
	return t.url
}

// Stop terminates the cloudflared process and waits for it to exit.
func (t *Tunnel) Stop() {
	if t == nil {
		return
	}
	t.once.Do(func() {
		t.cancel()
		select {
		case <-t.done:
		case <-time.After(3 * time.Second):
			if t.cmd != nil && t.cmd.Process != nil {
				_ = t.cmd.Process.Kill()
			}
		}
	})
}
