package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// The path of a user who works in a terminal: a token made in the web app, the
// protocol's handshake, a question, a paper order in two steps, and the end of
// the token with the password it was made under.
func TestIntegrationMCP(t *testing.T) {
	s := boot(t, options{})
	web, other := s.signIn(t), s.signIn(t)

	made := web.call("POST", "/api/me/tokens", `{"name":"Laptop","scope":"paper","days":30}`, 200)
	shape(t, made, "token", "id name scope hint createdAt expiresAt lastUsedAt expired")
	secret := str(t, made, "secret")
	web.fail("POST", "/api/me/tokens", `{"name":"Laptop","scope":"everything"}`, 400, "bad_request")
	other.fail("DELETE", "/api/me/tokens/"+str(t, made, "token.id"), nil, 404, "not_found")

	program := s.client(t) // no cookie
	ask := func(token, body string, status int, headers ...string) any {
		t.Helper()
		req := program.request("POST", "/mcp", body)
		req.Header.Del("Origin") // a program names none
		req.Header.Set("Authorization", "Bearer "+token)
		for i := 0; i < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		resp, b := program.send(req)
		if resp.StatusCode != status {
			t.Fatalf("%s: %d, want %d: %s", body, resp.StatusCode, status, b)
		}
		if len(b) == 0 {
			return nil
		}
		return decode(t, b)
	}
	tool := func(name string, args any) any {
		t.Helper()
		b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 9, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
		if err != nil {
			t.Fatal(err)
		}
		got := ask(secret, string(b), 200, "MCP-Protocol-Version", "2025-06-18").(map[string]any)["result"].(map[string]any)
		if got["isError"] != false {
			t.Fatalf("%s: %v", name, got)
		}
		return got["structuredContent"]
	}

	hello := ask(secret, `{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`, 200)
	if str(t, hello, "result.protocolVersion") != "2025-06-18" || str(t, hello, "result.serverInfo.name") != "foretrade" {
		t.Fatalf("initialize: %v", hello)
	}
	ask(secret, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, 202)
	if tools := list(t, ask(secret, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, 200), "result.tools"); len(tools) != 20 {
		t.Fatalf("%d tools", len(tools))
	}

	if answer := list(t, tool("hold_survival", map[string]any{"symbol": "BTC", "days": 30, "leverage": 20}), "answer"); len(answer) == 0 {
		t.Fatal("no answer to a hold")
	}
	seen := tool("preview_paper_order", map[string]any{"symbol": "ETH", "side": "long", "value_usd": 500})
	draft := map[string]any{"draft_id": str(t, seen, "draft_id")}
	first, again := tool("place_paper_order", draft), tool("place_paper_order", draft)
	if str(t, first, "trade.at") != str(t, again, "trade.at") || again.(map[string]any)["already_placed"] != true {
		t.Fatalf("placed twice: %v %v", first, again)
	}
	trades := list(t, web.call("GET", "/api/portfolio/trades", nil, 200), "trades")
	if len(trades) != 1 || str(t, trades[0], "source") != "agent" || str(t, trades[0], "note") != "Placed with an access token" {
		t.Fatalf("the web app shows %v", trades)
	}

	// The token opens nothing else, the session doesn't open /mcp, and another site's page gets nowhere.
	req := program.request("GET", "/api/portfolio", nil)
	req.Header.Set("Authorization", "Bearer "+secret)
	if resp, _ := program.send(req); resp.StatusCode != 401 {
		t.Fatalf("a token on /api: %d", resp.StatusCode)
	}
	const ping = `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	web.fail("POST", "/mcp", ping, 401, "unauthorized")
	ask(secret, ping, 403, "Origin", "https://rebound.example")
	ask(secret, ping, 200)

	web.call("POST", "/api/me/password", map[string]string{"currentPassword": testPassword, "newPassword": "another-long-passphrase"}, 200)
	ask(secret, ping, 401)
	if left := list(t, web.call("GET", "/api/me/tokens", nil, 200), "tokens"); len(left) != 0 {
		t.Fatalf("tokens outlived the password: %v", left)
	}
	if strings.Contains(s.logs.String(), secret) {
		t.Fatal("the token is in the log")
	}
}
