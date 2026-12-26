package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Bridge connects a program that only starts a command to a Foretrade
// server's /mcp: every line of in is one message, posted to base with token,
// and every answer is one line of out. It returns when in ends and all is answered.
//
// Messages are answered side by side, as the protocol allows; initialize is
// waited for, since what follows depends on it.
func Bridge(ctx context.Context, in io.Reader, out, log io.Writer, base, token string) error {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" || u.User != nil {
		return errors.New("FORETRADE_URL must be the address of your Foretrade, such as https://foretrade.example.com")
	}
	token = strings.TrimSpace(token)
	if !strings.HasPrefix(token, tokenPrefix) {
		return errors.New("FORETRADE_TOKEN must hold an access token from the web app's Account page, under Security")
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme == "http" && u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return errors.New("FORETRADE_URL must start with https://, or the token would cross the network in the clear")
	}
	u.Path, u.RawQuery, u.Fragment = strings.TrimSuffix(strings.TrimSuffix(u.Path, "/"), "/mcp")+"/mcp", "", ""

	b := &bridge{url: u.String(), token: token, out: out, log: log, client: &http.Client{Timeout: callTimeout + 10*time.Second,
		// The token goes to the address the user named and nowhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, 8)
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 0, 4096), maxMessage+1)
	for lines.Scan() {
		line := bytes.Clone(bytes.TrimSpace(lines.Bytes()))
		if len(line) == 0 {
			continue
		}
		var msg message
		json.Unmarshal(line, &msg) // the server refuses what is no message
		if msg.Method == "initialize" || msg.ID == nil {
			b.send(ctx, line, msg)
			continue
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			b.send(ctx, line, msg)
		})
	}
	return lines.Err()
}

type bridge struct {
	url, token string
	client     *http.Client
	log        io.Writer

	mu  sync.Mutex // of out and version
	out io.Writer
	// version is the one initialize agreed on, which later requests name.
	version string
}

func (b *bridge) send(ctx context.Context, line []byte, msg message) {
	answer, err := b.post(ctx, line)
	if err != nil {
		fmt.Fprintln(b.log, "foretrade:", err)
		if msg.ID == nil {
			return
		}
		answer, _ = json.Marshal(reply{Version: "2.0", ID: msg.ID, Error: &rpcError{-32000, err.Error()}})
	}
	if len(answer) == 0 {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if msg.Method == "initialize" {
		var got struct {
			Result struct{ ProtocolVersion string }
		}
		if json.Unmarshal(answer, &got) == nil {
			b.version = got.Result.ProtocolVersion
		}
	}
	b.out.Write(append(answer, '\n'))
}

// post sends one message and returns the answer as one line, or what to tell the user.
func (b *bridge) post(ctx context.Context, line []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.url, bytes.NewReader(line))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+b.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	b.mu.Lock()
	if b.version != "" {
		req.Header.Set("MCP-Protocol-Version", b.version)
	}
	b.mu.Unlock()
	res, err := b.client.Do(req)
	if err != nil {
		return nil, errors.New("Foretrade could not be reached: " + errors.Unwrap(err).Error())
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, errors.New("Foretrade's answer did not arrive whole")
	}
	if res.StatusCode == http.StatusAccepted {
		return nil, nil
	}
	var got struct {
		Version string `json:"jsonrpc"`
		Error   struct{ Message string }
	}
	var one bytes.Buffer
	if json.Unmarshal(body, &got) != nil || json.Compact(&one, body) != nil {
		return nil, fmt.Errorf("the address answered %d without a message. Is FORETRADE_URL right?", res.StatusCode)
	}
	if got.Version == "" { // refused before the protocol: no token, too many requests
		return nil, fmt.Errorf("Foretrade answered %d: %s", res.StatusCode, got.Error.Message)
	}
	return one.Bytes(), nil
}
