package provider

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"

	"github.com/Anshuman115/heliolytics/internal/ai"
)

const (
	maxModels     = 500
	maxModelsBody = 16 << 20
)

// Models lists the models of a service. An error is an *ai.Failure.
func Models(ctx context.Context, cfg Config) ([]ModelInfo, error) {
	return listModels(ctx, cfg, defaultLimits)
}

func listModels(parent context.Context, cfg Config, limits limits) ([]ModelInfo, error) {
	c, err := newClient(cfg, limits)
	if err != nil {
		return nil, &ai.Failure{Code: ai.CodeFailed, Cause: err}
	}
	parent, stop := context.WithTimeout(parent, limits.models)
	defer stop()
	x, ctx, done, err := c.open(parent, "", limits.models)
	if err != nil {
		return nil, asFailure(err)
	}
	defer done()
	body, err := c.get(ctx, x, "/models")
	if err != nil {
		return nil, asFailure(x.failure(parent, ctx, err))
	}
	return readModels(body)
}

// asFailure gives a stop by the caller a code too.
func asFailure(err error) error {
	var failure *ai.Failure
	if errors.As(err, &failure) {
		return failure
	}
	return &ai.Failure{Code: ai.CodeInterrupted, Cause: err}
}

func (c *client) get(ctx context.Context, x *exchange, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	res, err := x.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if x.err != nil {
		return nil, x.err
	}
	return io.ReadAll(io.LimitReader(res.Body, maxModelsBody))
}

func readModels(body []byte) ([]ModelInfo, error) {
	var list struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
		Models []struct {
			Slug       string `json:"slug"`
			Name       string `json:"display_name"`
			Visibility string `json:"visibility"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &list); err != nil || list.Data == nil && list.Models == nil {
		return nil, &ai.Failure{Code: ai.CodeFailed, Cause: errors.New("not a model list")}
	}
	models := []ModelInfo{}
	for _, model := range list.Data {
		models = append(models, ModelInfo{ID: model.ID, Name: cmp.Or(model.Name, model.ID)})
	}
	for _, model := range list.Models {
		if model.Visibility == "" || model.Visibility == "list" {
			models = append(models, ModelInfo{ID: model.Slug, Name: cmp.Or(model.Name, model.Slug)})
		}
	}
	models = slices.DeleteFunc(models, func(m ModelInfo) bool { return m.ID == "" })
	slices.SortFunc(models, func(a, b ModelInfo) int { return cmp.Compare(a.ID, b.ID) })
	return models[:min(len(models), maxModels)], nil
}
