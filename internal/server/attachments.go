// Chat attachments: files uploaded from the composer (+ button) stream into
// the Core Artifact Blob Store; the client passes the artifact_id to the
// model, which reads the blob itself in chunks via /api/attachments/read.
// Content is never inlined into the message — large documents would bloat
// the chat UI and the prompt.
package server

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strconv"
	"unicode/utf8"
)

// maxAttachmentSize caps a single upload at 20 MB.
const maxAttachmentSize = 20 << 20

// handleAttachmentUpload serves POST /api/attachments (multipart form, field
// "file"). Bytes stream into the Core Artifact Blob Store (v1.6 spec); the
// console keeps only the artifact_id reference — no local byte persistence.
// Store unreachable = 502 fail visible: an upload is a mutation, it never
// degrades to a local copy.
func (s *Server) handleAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxAttachmentSize+1<<20)
	if err := r.ParseMultipartForm(maxAttachmentSize); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "attachment too large or bad form (max 20 MB)"})
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing file field"})
		return
	}
	defer file.Close()

	if header.Size > maxAttachmentSize {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "attachment too large (max 20 MB)"})
		return
	}
	name := filepath.Base(header.Filename)
	id, size, err := s.storeArtifact(r.Context(), name, file)
	if err != nil {
		log.Printf("server: attachment upload failed user=%s name=%s: %v", s.auth.User(r), name, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "artifact store unavailable: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "size": size, "artifact_id": id})
}

// maxReadChunk caps one segment-read response at 256 KB so a single call can
// never push an oversized document into the model context.
const maxReadChunk = 256 << 10

// attachmentSegment is one byte-range read result plus the continuation
// metadata the reader needs to walk the artifact (next_offset, eof).
type attachmentSegment struct {
	Stored     string `json:"stored"` // artifact_id (legacy field name kept for readers)
	Total      int64  `json:"total"`
	Offset     int64  `json:"offset"`
	BytesRead  int    `json:"bytes_read"`
	NextOffset int64  `json:"next_offset"` // always the next byte to read; EOF says when to stop
	Encoding   string `json:"encoding"`    // text | base64
	Content    string `json:"content"`
	EOF        bool   `json:"eof"`
}

// readArtifactSegment streams one byte range of a stored artifact from the
// shared store. The store honors Range (206); if it answers 200 (full body)
// the console streams and discards up to the offset instead of buffering —
// no path ever holds the whole blob in memory.
func (s *Server) readArtifactSegment(ctx context.Context, id string, offset, maxBytes int64) (*attachmentSegment, error) {
	if !validArtifactID(id) {
		return nil, fmt.Errorf("invalid artifact id %q", id)
	}
	if offset < 0 {
		offset = 0
	}
	if maxBytes <= 0 {
		maxBytes = 64 << 10
	}
	if maxBytes > maxReadChunk {
		maxBytes = maxReadChunk
	}
	store := newArtifactStore(s.cfg.Cowork.SocketPath)
	rng := fmt.Sprintf("bytes=%d-%d", offset, offset+maxBytes-1)
	resp, err := store.download(ctx, id, rng)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body := resp.Body
	if resp.StatusCode == http.StatusOK && offset > 0 {
		// Store ignored Range: stream-discard the skipped prefix.
		if _, err := io.CopyN(io.Discard, body, offset); err != nil {
			return nil, fmt.Errorf("artifact %s: seek: %v", id, err)
		}
	}
	total := resp.ContentLength
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		var start, end, size int64
		if _, err := fmt.Sscanf(cr, "bytes %d-%d/%d", &start, &end, &size); err == nil {
			total = size
		}
	}
	buf := make([]byte, maxBytes)
	n, err := io.ReadFull(body, buf)
	if err == io.ErrUnexpectedEOF || err == io.EOF {
		err = nil
	}
	if err != nil {
		return nil, fmt.Errorf("read artifact %s: %v", id, err)
	}
	seg := encodeSegment(buf[:n])
	seg.Stored = id
	seg.Total = total
	seg.Offset = offset
	// NextOffset advances by the VALID bytes only: encodeSegment may hold
	// back 1-3 continuation bytes split at the segment edge.
	seg.NextOffset = offset + int64(seg.BytesRead)
	seg.EOF = seg.NextOffset >= total && total > 0
	if total == 0 {
		seg.EOF = int64(n) < maxBytes
	}
	return seg, nil
}

// encodeSegment classifies one byte range as text or base64. A fixed byte
// range can split a multibyte UTF-8 character at the segment edge: if the
// tail is 1-3 continuation bytes and the shorter prefix is valid UTF-8,
// hold those bytes back for the next segment instead of misclassifying the
// whole segment as binary. Genuinely binary content is base64-encoded in
// full.
func encodeSegment(segment []byte) *attachmentSegment {
	valid := len(segment)
	for !utf8.Valid(segment[:valid]) && len(segment)-valid < utf8.UTFMax-1 && valid > 0 {
		valid--
	}
	if !utf8.Valid(segment[:valid]) {
		valid = len(segment)
	}
	if !utf8.Valid(segment[:valid]) {
		return &attachmentSegment{Encoding: "base64", BytesRead: valid, Content: base64.StdEncoding.EncodeToString(segment[:valid])}
	}
	return &attachmentSegment{Encoding: "text", BytesRead: valid, Content: string(segment[:valid])}
}

// handleAttachmentRead serves GET /api/attachments/read?artifact_id=&offset=&max_bytes=.
// Returns one byte-range segment of the stored artifact plus the metadata
// the reader needs to continue (total size, next offset). Segmented reads
// keep large documents out of the prompt: the model fetches only the chunk
// it is working through instead of pulling the whole blob at once.
func (s *Server) handleAttachmentRead(w http.ResponseWriter, r *http.Request) {
	offset, _ := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	maxBytes, _ := strconv.ParseInt(r.URL.Query().Get("max_bytes"), 10, 64)
	seg, err := s.readArtifactSegment(r.Context(), r.URL.Query().Get("artifact_id"), offset, maxBytes)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	log.Printf("server: artifact read user=%s id=%s offset=%d bytes=%d", s.auth.User(r), seg.Stored, seg.Offset, seg.BytesRead)
	writeJSON(w, http.StatusOK, seg)
}
