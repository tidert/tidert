package runware

import (
	"context"
	"errors"
	"strconv"
	"time"

	bifrost "github.com/maximhq/bifrost/core"
	runware "github.com/maximhq/bifrost/core/providers/runware"
	schemas "github.com/maximhq/bifrost/core/schemas"

	"github.com/fluxrt/fluxrt/gateway/internal/modal"
)

const pollInterval = 3 * time.Second

type Provider struct {
	inner *runware.RunwareProvider
}

func New() (*Provider, error) {
	logger := bifrost.NewDefaultLogger(schemas.LogLevelInfo)
	inner, err := runware.NewRunwareProvider(&schemas.ProviderConfig{}, logger)
	if err != nil {
		return nil, err
	}
	return &Provider{inner: inner}, nil
}

func keyFor(apiKey string) schemas.Key {
	return schemas.Key{Value: schemas.SecretVar{Val: apiKey}}
}

func (p *Provider) Generate(ctx context.Context, modelRealID, apiKey string, req modal.ImageGenerateRequest) (*modal.ImageGenerateResponse, error) {
	if apiKey == "" {
		return nil, errors.New("runware: missing api key")
	}
	if req.Prompt == "" {
		return nil, errors.New("runware: prompt is required")
	}
	n := req.N
	if n <= 0 {
		n = 1
	}
	params := &schemas.ImageGenerationParameters{N: &n}
	if req.Size != "" {
		params.Size = &req.Size
	}

	bfCtx := schemas.NewBifrostContext(ctx, time.Now().Add(2*time.Minute))
	defer bfCtx.Cancel()

	resp, bfErr := p.inner.ImageGeneration(bfCtx, keyFor(apiKey), &schemas.BifrostImageGenerationRequest{
		Provider: schemas.Runware,
		Model:    modelRealID,
		Input:    &schemas.ImageGenerationInput{Prompt: req.Prompt},
		Params:   params,
	})
	if bfErr != nil {
		return nil, bifrostErrToErr(bfErr)
	}

	imgs := make([]modal.GeneratedImage, 0, len(resp.Data))
	for _, d := range resp.Data {
		imgs = append(imgs, modal.GeneratedImage{URL: d.URL, B64JSON: d.B64JSON, RevisedPrompt: d.RevisedPrompt})
	}
	return &modal.ImageGenerateResponse{Images: imgs}, nil
}

func (p *Provider) VideoProvider() modal.VideoProvider {
	return &videoFacade{p: p}
}

type videoFacade struct{ p *Provider }

func (f *videoFacade) Generate(ctx context.Context, modelRealID, apiKey string, req modal.VideoGenerateRequest) (*modal.VideoGenerateResponse, error) {
	return f.p.generateVideo(ctx, modelRealID, apiKey, req)
}

func (p *Provider) generateVideo(ctx context.Context, modelRealID, apiKey string, req modal.VideoGenerateRequest) (*modal.VideoGenerateResponse, error) {
	if apiKey == "" {
		return nil, errors.New("runware: missing api key")
	}
	if req.Prompt == "" {
		return nil, errors.New("runware: prompt is required")
	}
	params := &schemas.VideoGenerationParameters{}
	if req.Duration > 0 {
		seconds := formatSeconds(req.Duration)
		params.Seconds = &seconds
	}
	if req.Resolution != "" {
		params.Size = req.Resolution
	}
	if req.Seed != 0 {
		seed := req.Seed
		params.Seed = &seed
	}
	if len(req.Extra) > 0 {
		params.ExtraParams = req.Extra
	}

	key := keyFor(apiKey)

	submitCtx := schemas.NewBifrostContext(ctx, time.Now().Add(2*time.Minute))
	job, bfErr := p.inner.VideoGeneration(submitCtx, key, &schemas.BifrostVideoGenerationRequest{
		Provider: schemas.Runware,
		Model:    modelRealID,
		Input:    &schemas.VideoGenerationInput{Prompt: req.Prompt},
		Params:   params,
	})
	submitCtx.Cancel()
	if bfErr != nil {
		return nil, bifrostErrToErr(bfErr)
	}

	for {
		if out, done, err := videoResultFrom(job); done {
			return out, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pollInterval):
		}

		pollCtx := schemas.NewBifrostContext(ctx, time.Now().Add(30*time.Second))
		var bfErr *schemas.BifrostError
		job, bfErr = p.inner.VideoRetrieve(pollCtx, key, &schemas.BifrostVideoRetrieveRequest{
			Provider: schemas.Runware,
			ID:       job.ID,
		})
		pollCtx.Cancel()
		if bfErr != nil {
			return nil, bifrostErrToErr(bfErr)
		}
	}
}

func videoResultFrom(job *schemas.BifrostVideoGenerationResponse) (*modal.VideoGenerateResponse, bool, error) {
	switch job.Status {
	case schemas.VideoStatusFailed:
		msg := "runware: video generation failed"
		if job.Error != nil && job.Error.Message != "" {
			msg = "runware: " + job.Error.Message
		}
		return nil, true, errors.New(msg)
	case schemas.VideoStatusCompleted:
		if len(job.Videos) == 0 || job.Videos[0].URL == nil {
			return nil, true, errors.New("runware: video completed with no URL")
		}
		v := job.Videos[0]
		contentType := v.ContentType
		if contentType == "" {
			contentType = "video/mp4"
		}
		return &modal.VideoGenerateResponse{
			URL:         *v.URL,
			ContentType: contentType,
		}, true, nil
	default:
		return nil, false, nil
	}
}

func formatSeconds(d int) string {
	return strconv.Itoa(d)
}

func bifrostErrToErr(bfErr *schemas.BifrostError) error {
	if bfErr == nil {
		return nil
	}
	if bfErr.Error != nil && bfErr.Error.Message != "" {
		return errors.New(bfErr.Error.Message)
	}
	return errors.New("runware: upstream error")
}
