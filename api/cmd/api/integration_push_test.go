package main

import (
	"strings"
	"testing"
)

// With SECRET_KEY the server makes its push key and takes a browser's
// subscription, but never one that points anywhere else; without it the
// settings say push is off instead of failing.
func TestIntegrationPush(t *testing.T) {
	channels := func(t *testing.T, reply any) map[string]any {
		c, ok := reply.(map[string]any)["channels"].(map[string]any)
		if !ok {
			t.Fatalf("reply %v", reply)
		}
		return c
	}
	t.Run("with SECRET_KEY", func(t *testing.T) {
		s := boot(t, options{secret: strings.Repeat("0f", 32)})
		c := s.signIn(t)
		push := channels(t, c.call("GET", "/api/notifications/channels", nil, 200))["push"].(map[string]any)
		key, _ := push["publicKey"].(string)
		if push["available"] != true || len(key) != 87 {
			t.Fatalf("push %v", push)
		}
		// A real browser's keys (RFC 8291's example); nothing is sent to it here.
		body := map[string]any{"endpoint": "https://fcm.googleapis.com/fcm/send/abc", "name": "Android, Chrome", "publicKey": key, "auth": "BTBZMqHH6r4Tts7J_aSIgg",
			"p256dh": "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"}
		reply := c.call("POST", "/api/notifications/channels/push", body, 200)
		id := reply.(map[string]any)["id"].(string)
		if list := channels(t, reply)["push"].(map[string]any)["devices"].([]any); len(list) != 1 || list[0].(map[string]any)["name"] != "Android, Chrome" {
			t.Fatalf("devices %v", list)
		}
		body["endpoint"] = s.url + "/api/me"
		c.call("POST", "/api/notifications/channels/push", body, 400)
		s.signIn(t).call("DELETE", "/api/notifications/channels/push/"+id, nil, 404) // someone else
		c.call("DELETE", "/api/notifications/channels/push/"+id, nil, 200)
	})
	t.Run("without", func(t *testing.T) {
		c := boot(t, options{}).signIn(t)
		push := channels(t, c.call("GET", "/api/notifications/channels", nil, 200))["push"].(map[string]any)
		if push["available"] != false || push["publicKey"] != nil {
			t.Fatalf("push %v", push)
		}
	})
}
