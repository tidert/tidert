//go:build !onnx

package backend

import (
	"errors"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/embeddings/models"
)

func NewONNX(modelDir string) (Backend, error) {
	return nil, errors.New("backend: ONNX support not compiled in (build with -tags onnx)")
}

func NewONNXWithFile(modelDir, modelFile string) (Backend, error) {
	return nil, errors.New("backend: ONNX support not compiled in (build with -tags onnx)")
}

func NewONNXFromSpec(modelDir, modelFile string, spec models.Spec) (Backend, error) {
	return nil, errors.New("backend: ONNX support not compiled in (build with -tags onnx)")
}

func NewONNXCrossEncoder(modelDir, modelFile string, spec models.Spec) (CrossEncoder, error) {
	return nil, errors.New("backend: ONNX support not compiled in (build with -tags onnx)")
}
