package autosearch

import "context"

func (e *Engine) recordStatistics(ctx context.Context, req SearchRequest, sr ScoredRelease) {
	if e.indexerSvc != nil {
		e.indexerSvc.RecordEvaluation(ctx, sr.Result, req.MediaType, sr.IdentityState, sr.QualityState, sr.RejectReason)
	}
}
