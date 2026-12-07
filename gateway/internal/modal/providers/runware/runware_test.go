package runware

import (
	"testing"

	schemas "github.com/maximhq/bifrost/core/schemas"
)

func TestVideoResultFrom_InProgressKeepsPolling(t *testing.T) {
	job := &schemas.BifrostVideoGenerationResponse{Status: schemas.VideoStatusInProgress}
	out, done, err := videoResultFrom(job)
	if done {
		t.Fatalf("in-progress job should not be done: out=%v err=%v", out, err)
	}
	if out != nil || err != nil {
		t.Fatalf("in-progress job should return nil,nil: out=%v err=%v", out, err)
	}
}

func TestVideoResultFrom_QueuedKeepsPolling(t *testing.T) {
	job := &schemas.BifrostVideoGenerationResponse{Status: schemas.VideoStatusQueued}
	_, done, _ := videoResultFrom(job)
	if done {
		t.Fatal("queued job should not be done")
	}
}

func TestVideoResultFrom_FailedReturnsError(t *testing.T) {
	job := &schemas.BifrostVideoGenerationResponse{
		Status: schemas.VideoStatusFailed,
		Error:  &schemas.VideoCreateError{Message: "content policy violation"},
	}
	out, done, err := videoResultFrom(job)
	if !done {
		t.Fatal("failed job must be terminal")
	}
	if out != nil {
		t.Fatalf("failed job must not return a video: %v", out)
	}
	if err == nil {
		t.Fatal("failed job must return an error")
	}
}

func TestVideoResultFrom_FailedWithoutErrorDetailStillErrors(t *testing.T) {
	job := &schemas.BifrostVideoGenerationResponse{Status: schemas.VideoStatusFailed}
	_, done, err := videoResultFrom(job)
	if !done || err == nil {
		t.Fatalf("failed job with no error detail must still be terminal+error: done=%v err=%v", done, err)
	}
}

func TestVideoResultFrom_CompletedWithoutURLErrors(t *testing.T) {
	job := &schemas.BifrostVideoGenerationResponse{Status: schemas.VideoStatusCompleted}
	out, done, err := videoResultFrom(job)
	if !done {
		t.Fatal("completed job must be terminal")
	}
	if out != nil {
		t.Fatalf("completed job with no videos must not return a result: %v", out)
	}
	if err == nil {
		t.Fatal("completed job with no video URL must error, not silently succeed")
	}
}

func TestVideoResultFrom_CompletedReturnsVideo(t *testing.T) {
	url := "https://cdn.runware.ai/videos/abc123.mp4"
	job := &schemas.BifrostVideoGenerationResponse{
		Status: schemas.VideoStatusCompleted,
		Videos: []schemas.VideoOutput{{URL: &url, ContentType: "video/mp4"}},
	}
	out, done, err := videoResultFrom(job)
	if !done || err != nil {
		t.Fatalf("done=%v err=%v", done, err)
	}
	if out == nil || out.URL != url {
		t.Fatalf("got %+v want URL=%s", out, url)
	}
	if out.ContentType != "video/mp4" {
		t.Fatalf("content type = %q", out.ContentType)
	}
}

func TestVideoResultFrom_CompletedDefaultsContentType(t *testing.T) {
	url := "https://cdn.runware.ai/videos/abc123"
	job := &schemas.BifrostVideoGenerationResponse{
		Status: schemas.VideoStatusCompleted,
		Videos: []schemas.VideoOutput{{URL: &url}},
	}
	out, _, err := videoResultFrom(job)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.ContentType != "video/mp4" {
		t.Fatalf("content type = %q, want default video/mp4", out.ContentType)
	}
}

func TestFormatSeconds(t *testing.T) {
	cases := []struct {
		in   int
		want string
	}{
		{0, "0"},
		{8, "8"},
		{60, "60"},
	}
	for _, c := range cases {
		if got := formatSeconds(c.in); got != c.want {
			t.Fatalf("formatSeconds(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestKeyFor(t *testing.T) {
	k := keyFor("sk-test-123")
	if k.Value.GetValue() != "sk-test-123" {
		t.Fatalf("got %q", k.Value.GetValue())
	}
}

func TestBifrostErrToErr(t *testing.T) {
	if err := bifrostErrToErr(nil); err != nil {
		t.Fatalf("nil bfErr must map to nil error, got %v", err)
	}
	withMsg := &schemas.BifrostError{Error: &schemas.ErrorField{Message: "rate limited"}}
	if err := bifrostErrToErr(withMsg); err == nil || err.Error() != "rate limited" {
		t.Fatalf("got %v", err)
	}
	empty := &schemas.BifrostError{}
	if err := bifrostErrToErr(empty); err == nil {
		t.Fatal("bfErr with no message detail must still produce a non-nil error")
	}
}
