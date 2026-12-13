package store

import (
	"context"

	"github.com/Anshuman115/heliolytics/internal/health"
	"github.com/Anshuman115/heliolytics/internal/store/db"
)

func (t *Tx) writeDeviceInfo(ctx context.Context, meta SessionMeta, auth []health.StrapAuthInfo, sizes []health.StrapConnectionSize) error {
	observedAt := tsAt(meta.EndedAt)
	for _, row := range auth {
		var ids []int16
		if row.BoundAppIDs != nil {
			ids = make([]int16, len(row.BoundAppIDs))
			for i, id := range row.BoundAppIDs {
				ids[i] = int16(id)
			}
		}
		if err := t.q.InsertStrapAuthInfo(ctx, db.InsertStrapAuthInfoParams{
			SessionID: meta.ID, EntryIndex: int32(row.EntryIndex), ReceivedAt: tsAt(row.ReceivedAt),
			Status: int16(row.Status), Version: int2Ptr(row.Version), ApiLevel: int4Ptr(row.APILevel),
			AllowLocalBinding: int2Ptr(row.AllowLocalBinding), SupportsPrepareBind: int2Ptr(row.SupportsPrepareBind),
			BoundAppIds: ids, SupportsDeviceReady: int2Ptr(row.SupportsDeviceReady),
			NewBindingProcedure: int2Ptr(row.NewBindingProcedure), UnbindToSystemCleanPage: int2Ptr(row.UnbindToSystemCleanPage),
			Raw: row.Raw, ObservedAt: observedAt,
		}); err != nil {
			return err
		}
	}
	for _, row := range sizes {
		if err := t.q.InsertStrapConnectionSize(ctx, db.InsertStrapConnectionSizeParams{
			SessionID: meta.ID, EntryIndex: int32(row.EntryIndex), ReceivedAt: tsAt(row.ReceivedAt),
			N: int32(row.N), Raw: row.Raw, ObservedAt: observedAt,
		}); err != nil {
			return err
		}
	}
	return nil
}

// LatestStrapAuthInfo returns the newest decoded auth-info row, or nil.
func (s *Store) LatestStrapAuthInfo(ctx context.Context) (*health.StrapAuthInfo, error) {
	row, err := s.q.LatestStrapAuthInfo(ctx)
	if err != nil {
		return nil, err
	}
	return &health.StrapAuthInfo{
		EntryIndex: int(row.EntryIndex), ReceivedAt: row.ReceivedAt.Time,
		Status: int(row.Status), Version: int2Val(row.Version), APILevel: int4Val(row.ApiLevel),
		AllowLocalBinding: int2Val(row.AllowLocalBinding), SupportsPrepareBind: int2Val(row.SupportsPrepareBind),
		BoundAppIDs: int16List(row.BoundAppIds), SupportsDeviceReady: int2Val(row.SupportsDeviceReady),
		NewBindingProcedure: int2Val(row.NewBindingProcedure), UnbindToSystemCleanPage: int2Val(row.UnbindToSystemCleanPage),
		Raw: row.Raw,
	}, nil
}

// LatestStrapConnectionSize returns the newest decoded connection-size row, or nil.
func (s *Store) LatestStrapConnectionSize(ctx context.Context) (*health.StrapConnectionSize, error) {
	row, err := s.q.LatestStrapConnectionSize(ctx)
	if err != nil {
		return nil, err
	}
	return &health.StrapConnectionSize{
		EntryIndex: int(row.EntryIndex), ReceivedAt: row.ReceivedAt.Time, N: int(row.N), Raw: row.Raw,
	}, nil
}

func int16List(values []int16) []int {
	if values == nil {
		return nil
	}
	out := make([]int, len(values))
	for i, v := range values {
		out[i] = int(v)
	}
	return out
}
