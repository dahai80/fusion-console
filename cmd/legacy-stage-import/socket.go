package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"time"
)

// socketClient is a newline-delimited JSON-RPC 2.0 client over the
// domain-factory UDS socket — the same framing the console pipeline client uses.
type socketClient struct {
	conn   net.Conn
	reader *bufio.Reader
	next   int64
}

func newSocketClient(path string) (*socketClient, error) {
	conn, err := net.DialTimeout("unix", path, 5*time.Second)
	if err != nil {
		return nil, err
	}
	return &socketClient{conn: conn, reader: bufio.NewReader(conn)}, nil
}

func (c *socketClient) close() error { return c.conn.Close() }

// stagePut upserts one lead's migrated pipeline state.
func (c *socketClient) stagePut(s legacyState) error {
	params := map[string]any{
		"canonical_id": s.CanonicalID,
		"stage":        s.Stage,
	}
	if s.Analysis != "" {
		params["analysis"] = json.RawMessage(s.Analysis)
	}
	if s.Quote != "" {
		params["quote"] = json.RawMessage(s.Quote)
	}
	if s.Reject != "" {
		params["reject"] = json.RawMessage(s.Reject)
	}
	c.next++
	return c.call(map[string]any{"id": c.next, "method": "stage.put", "params": params})
}

// leadCreate upserts one legacy snapshot lead (dedup on source+external_ref
// is daemon-side: INSERT OR IGNORE returns the existing row unchanged).
func (c *socketClient) leadCreate(source, externalRef, title, raw string) error {
	c.next++
	return c.call(map[string]any{
		"id":     c.next,
		"method": "lead.create",
		"params": map[string]any{
			"source":       source,
			"external_ref": externalRef,
			"title":        title,
			"raw":          raw,
		},
	})
}

func (c *socketClient) call(req map[string]any) error {
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if _, err := c.conn.Write(append(data, '\n')); err != nil {
		return err
	}
	line, err := c.reader.ReadString('\n')
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	var resp struct {
		Error *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil {
		return fmt.Errorf("decode response %q: %w", line, err)
	}
	if resp.Error != nil {
		return fmt.Errorf("rpc error %d: %s", resp.Error.Code, resp.Error.Message)
	}
	return nil
}
