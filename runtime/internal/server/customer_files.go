package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

// CustomerMedia keeps what a customer sent that the agent reads only as words
// (a voice message's transcription, a file's summary), so the business sees and
// plays the original in the conversation. It hangs on the message it came with.
type CustomerMedia struct {
	ID        string `gorm:"size:64;primaryKey"`
	UserID    string `gorm:"size:128;not null;index"`
	SessionID string `gorm:"size:128;not null;index:idx_customer_media_session"`
	Seq       uint64 `gorm:"not null;index:idx_customer_media_session"`
	Hash      string `gorm:"size:128;not null"`
	Mime      string `gorm:"size:120;not null;default:''"`
	Name      string `gorm:"size:300;not null;default:''"`
	Size      int64  `gorm:"not null;default:0"`
	CreatedAt time.Time
}

func (CustomerMedia) TableName() string { return "customer_media" }

func (d *Daemon) customerMediaReady() bool {
	if d.gdb == nil {
		return false
	}
	if !d.gdb.Migrator().HasTable(&CustomerMedia{}) {
		_ = d.gdb.AutoMigrate(&CustomerMedia{})
	}
	return d.gdb.Migrator().HasTable(&CustomerMedia{})
}

// keepCustomerFile stores a voice message or a file the customer sent.
func (d *Daemon) keepCustomerFile(ctx context.Context, data []byte, mime, name string) *sessionstore.BlobRef {
	if d.blobStore == nil || len(data) == 0 {
		return nil
	}
	mime = strings.TrimSpace(strings.SplitN(mime, ";", 2)[0])
	if mime == "" || mime == "application/octet-stream" {
		mime = http.DetectContentType(data)
	}
	ref, err := d.blobStore.Put(ctx, mime, bytes.NewReader(data))
	if err != nil {
		return nil
	}
	ref.Name = strings.TrimSpace(name)
	return &ref
}

// splitCustomerBlobs keeps the photos for the agent and sets the rest aside.
func splitCustomerBlobs(blobs []sessionstore.BlobRef) (pics, files []sessionstore.BlobRef) {
	for _, b := range blobs {
		if strings.HasPrefix(b.Mime, "image/") {
			pics = append(pics, b)
		} else {
			files = append(files, b)
		}
	}
	return pics, files
}

func (d *Daemon) recordCustomerFiles(ctx context.Context, owner, sessionID string, seq uint64, files []sessionstore.BlobRef) {
	if len(files) == 0 || seq == 0 || !d.customerMediaReady() {
		return
	}
	for _, f := range files {
		row := CustomerMedia{ID: uuid.NewString(), UserID: owner, SessionID: sessionID, Seq: seq, Hash: f.Hash, Mime: f.Mime, Name: f.Name, Size: f.Size, CreatedAt: time.Now().UTC()}
		if err := d.gdb.WithContext(ctx).Create(&row).Error; err != nil && d.logger != nil {
			d.logger.Warn("customer media not kept", "session", sessionID, "err", err.Error())
		}
	}
}

// threadMedia lists what a message carries for the business to see: the customer's
// photos, voice messages and files, each served by the conversation's own route.
func threadMedia(sessionID, role string, attachments []sessionstore.BlobRef, files []CustomerMedia) []map[string]any {
	return mediaUnder("/api/customers/threads/"+url.PathEscape(sessionID)+"/media/", role, attachments, files)
}

// mediaUnder is threadMedia for a conversation whose files are served at base.
func mediaUnder(base, role string, attachments []sessionstore.BlobRef, files []CustomerMedia) []map[string]any {
	var out []map[string]any
	add := func(hash, mime, name string, size int64) {
		if !isHexHash(hash) {
			return
		}
		kind := "file"
		switch {
		case strings.HasPrefix(mime, "image/"):
			kind = "photo"
		case strings.HasPrefix(mime, "audio/"):
			kind = "voice"
		case strings.HasPrefix(mime, "video/"):
			kind = "video"
		}
		out = append(out, map[string]any{
			"kind": kind, "mime": mime, "name": name, "size": size,
			"url": base + hash,
		})
	}
	if role == "user" {
		for _, a := range attachments {
			add(a.Hash, a.Mime, a.Name, a.Size)
		}
	}
	for _, f := range files {
		add(f.Hash, f.Mime, f.Name, f.Size)
	}
	return out
}

func hasPhoto(media []map[string]any) bool {
	for _, m := range media {
		if m["kind"] == "photo" {
			return true
		}
	}
	return false
}

// GET /api/customers/threads/{session_id}/media/{hash} — one thing the customer
// sent, for the business the conversation belongs to only.
func (d *Daemon) customerThreadMedia(w http.ResponseWriter, r *http.Request) {
	userID := userIDOf(r.Context())
	th, ok := d.ownedThread(r, userID)
	if !ok || d.blobStore == nil {
		writeError(w, http.StatusNotFound, "not_found", "no such customer conversation")
		return
	}
	d.serveThreadBlob(w, r, userID, th.SessionID)
}

// mediaSignedTTL is how long a signed address to a file of the object store works.
const mediaSignedTTL = 10 * time.Minute

// serveThreadBlob sends one file a conversation holds, to the business it belongs to.
func (d *Daemon) serveThreadBlob(w http.ResponseWriter, r *http.Request, userID, sessionID string) {
	hash := chi.URLParam(r, "hash")
	mime, name, found := d.threadOwnsBlob(r.Context(), userID, sessionID, hash)
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "nothing like this in the conversation")
		return
	}
	disposition := "inline"
	if !strings.HasPrefix(mime, "image/") && !strings.HasPrefix(mime, "audio/") && !strings.HasPrefix(mime, "video/") {
		disposition = "attachment"
	}
	if name != "" {
		disposition += "; filename*=UTF-8''" + url.PathEscape(name)
	}
	mime = firstNonEmpty(mime, "application/octet-stream")
	// Kept in the object store: the business reads it there, its bytes never go through this server.
	if signed := d.blobStore.SignedURL(r.Context(), hash, mime, disposition, mediaSignedTTL); signed != "" {
		w.Header().Set("Cache-Control", "private, no-store")
		http.Redirect(w, r, signed, http.StatusFound)
		return
	}
	rc, err := d.blobStore.Get(r.Context(), hash)
	if err != nil {
		writeError(w, http.StatusNotFound, "not_found", "this file is no longer kept")
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", disposition)
	_, _ = io.Copy(w, rc)
}

// threadOwnsBlob says whether the blob came with this conversation, and how to serve it.
func (d *Daemon) threadOwnsBlob(ctx context.Context, owner, sessionID, hash string) (string, string, bool) {
	if !isHexHash(hash) {
		return "", "", false
	}
	for _, list := range d.customerFilesOf(ctx, owner, sessionID) {
		for _, f := range list {
			if f.Hash == hash {
				return f.Mime, f.Name, true
			}
		}
	}
	if d.sessionStore == nil {
		return "", "", false
	}
	st, err := d.sessionStore.State(sessionID)
	if err != nil || st == nil {
		return "", "", false
	}
	st.RLock()
	defer st.RUnlock()
	for _, m := range st.Messages {
		if m.Role != "user" {
			continue
		}
		for _, a := range m.Attachments {
			if a.Hash == hash {
				return a.Mime, a.Name, true
			}
		}
	}
	return "", "", false
}

// customerFilesOf gives each message of a conversation the files it came with.
func (d *Daemon) customerFilesOf(ctx context.Context, owner, sessionID string) map[uint64][]CustomerMedia {
	out := map[uint64][]CustomerMedia{}
	if !d.customerMediaReady() {
		return out
	}
	var rows []CustomerMedia
	d.gdb.WithContext(ctx).Where("user_id = ? AND session_id = ?", owner, sessionID).Order("created_at").Limit(2000).Find(&rows)
	for _, r := range rows {
		out[r.Seq] = append(out[r.Seq], r)
	}
	return out
}
