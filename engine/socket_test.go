package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/websocket"
)

func TestSocket(t *testing.T) {
	defer closeSockets()
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := websocket.Upgrader{}
		c, e := u.Upgrade(w, r, nil)
		if e != nil {
			return
		}
		defer c.Close()
		k, data, e := c.ReadMessage()
		if e == nil {
			c.WriteMessage(k, data)
		}
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	tr := server.Client().Transport.(*http.Transport)
	tr.DialContext = (&net.Dialer{}).DialContext
	call := func(op, body string) (int, string) {
		res, b := fetch(context.Background(), tr, "POST", server.URL+socketPath+op, map[string]string{"X-Pad-Socket": "1", "Origin": server.URL}, []byte(body), true)
		return res.Status, string(b)
	}
	if code, _ := call("open", `{"URL":"wss://other.invalid/"}`); code != 403 {
		t.Fatal("allowed cross-origin socket")
	}
	code, reply := call("open", `{"url":"ws`+server.URL[4:]+`/"}`)
	var result map[string]string
	if code != 200 || json.Unmarshal([]byte(reply), &result) != nil {
		t.Fatal("open failed", code)
	}
	suffix := "?id=" + result["id"]
	if c, _ := call("send"+suffix, "hello"); c != 200 {
		t.Fatal("send failed")
	}
	code, reply = call("poll"+suffix, "")
	var batch []frame
	if code != 200 || json.Unmarshal([]byte(reply), &batch) != nil || len(batch) != 1 || string(batch[0].Data) != "hello" {
		t.Fatal("missed echo", code, reply)
	}
}
