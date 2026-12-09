package checkpoint

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mikekomari/catena-audit/internal/alert"
	"github.com/mikekomari/catena-audit/internal/chain"
	"github.com/mikekomari/catena-audit/internal/metrics"
	"github.com/mikekomari/catena-audit/internal/platform/db/store"
)

// ErrDisabled means no signing key is configured.
var ErrDisabled = errors.New("checkpoints are not configured")

// ErrEmptyChain means there is nothing to checkpoint yet.
var ErrEmptyChain = errors.New("the chain has no events yet")

// BrokenError means verification failed, so nothing was signed.
type BrokenError struct {
	Seq    int64
	Reason string
}

func (e *BrokenError) Error() string {
	return fmt.Sprintf("chain broken at seq %d (%s); not signed", e.Seq, e.Reason)
}

// Service creates and lists checkpoints. Signer nil means disabled.
// Publisher nil means checkpoints stay on the server only (ADR 0012).
type Service struct {
	Pool      *pgxpool.Pool
	Signer    *Signer
	Publisher Publisher
	Alerts    alert.Sender // nil: no alerts (ADR 0013)
	Log       *slog.Logger
	Metrics   *metrics.Metrics
	Now       func() time.Time

	kickOnce        sync.Once
	kick            chan struct{}
	keyPublished    atomic.Bool
	failedPublishes atomic.Int32 // consecutive runs that hit a transport error
}

// publishFailingAfter is how many failed runs in a row raise an alert.
const publishFailingAfter = 3

func (s *Service) kickCh() chan struct{} {
	s.kickOnce.Do(func() { s.kick = make(chan struct{}, 1) })
	return s.kick
}

// notify asks the loop to publish soon, without waiting for the next tick.
func (s *Service) notify() {
	if s.Publisher == nil {
		return
	}
	select {
	case s.kickCh() <- struct{}{}:
	default:
	}
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) count(result string) {
	if s.Metrics != nil {
		s.Metrics.Checkpoints.WithLabelValues(result).Inc()
	}
}

// FromRow renders a stored checkpoint.
func FromRow(r store.Checkpoint) Checkpoint {
	return Checkpoint{
		Version: Version, EnvironmentID: r.EnvironmentID, Seq: r.Seq,
		HeadHash:  hex.EncodeToString(r.HeadHash),
		IssuedAt:  chain.FormatTime(r.IssuedAt),
		KeyID:     r.KeyID,
		Signature: base64.StdEncoding.EncodeToString(r.Signature),
	}
}

// Create checkpoints the environment's current head. It returns the newest
// checkpoint with created=false when that already covers the head. Callers
// must have checked that the environment belongs to the caller's workspace.
func (s *Service) Create(ctx context.Context, envID uuid.UUID) (Checkpoint, bool, error) {
	if s.Signer == nil {
		return Checkpoint{}, false, ErrDisabled
	}
	cp, created, err := s.create(ctx, envID)
	switch {
	case err == nil && created:
		s.count("created")
		s.notify()
	case err == nil:
		s.count("unchanged")
	case errors.As(err, new(*BrokenError)):
		s.count("chain_broken")
		var b *BrokenError
		errors.As(err, &b)
		alert.Send(s.Alerts, alert.ChainBroken(envID, b.Seq, b.Reason, "checkpoint run", ""))
	case errors.Is(err, ErrEmptyChain):
	default:
		s.count("error")
	}
	return cp, created, err
}

func (s *Service) create(ctx context.Context, envID uuid.UUID) (Checkpoint, bool, error) {
	keyID := s.Signer.KeyID()

	// Verify inside one REPEATABLE READ snapshot, so the head we sign is the
	// head we checked. Events are append-only, so the hash at that seq can
	// never legitimately change after the snapshot ends.
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Checkpoint{}, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := store.New(tx)

	head, err := q.GetChainHead(ctx, envID)
	if err != nil {
		return Checkpoint{}, false, fmt.Errorf("read chain head: %w", err)
	}
	if head.Seq == 0 {
		return Checkpoint{}, false, ErrEmptyChain
	}

	afterSeq, afterHash := int64(0), chain.Genesis
	latest, err := q.LatestCheckpoint(ctx, store.LatestCheckpointParams{EnvironmentID: envID, KeyID: keyID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return Checkpoint{}, false, fmt.Errorf("read latest checkpoint: %w", err)
	default:
		// The event the last checkpoint names must still carry its hash.
		hash, err := q.GetEventHashAtSeq(ctx, store.GetEventHashAtSeqParams{EnvironmentID: envID, Seq: latest.Seq})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !bytes.Equal(hash, latest.HeadHash)) {
			return Checkpoint{}, false, &BrokenError{Seq: latest.Seq, Reason: "checkpoint_mismatch"}
		}
		if err != nil {
			return Checkpoint{}, false, fmt.Errorf("read checkpointed event: %w", err)
		}
		if latest.Seq == head.Seq {
			return FromRow(latest), false, nil
		}
		afterSeq, afterHash = latest.Seq, latest.HeadHash
	}

	res, err := chain.VerifyFrom(ctx, q, envID, afterSeq, afterHash)
	if err != nil {
		return Checkpoint{}, false, err
	}
	if !res.OK {
		return Checkpoint{}, false, &BrokenError{Seq: res.BrokenSeq, Reason: res.Reason}
	}
	_ = tx.Rollback(ctx)

	cp, err := s.Signer.Sign(envID, head.Seq, head.HeadHash, s.now())
	if err != nil {
		return Checkpoint{}, false, err
	}
	sig, err := base64.StdEncoding.DecodeString(cp.Signature)
	if err != nil {
		return Checkpoint{}, false, err
	}
	issued, err := time.Parse(chain.TimeLayout, cp.IssuedAt)
	if err != nil {
		return Checkpoint{}, false, err
	}
	w := store.New(s.Pool)
	row, err := w.InsertCheckpoint(ctx, store.InsertCheckpointParams{
		EnvironmentID: envID, Seq: head.Seq, HeadHash: head.HeadHash,
		IssuedAt: issued, KeyID: keyID, Signature: sig,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		// Someone else checkpointed this head at the same moment.
		existing, err := w.GetCheckpointAt(ctx, store.GetCheckpointAtParams{EnvironmentID: envID, Seq: head.Seq, KeyID: keyID})
		if err != nil {
			return Checkpoint{}, false, fmt.Errorf("read concurrent checkpoint: %w", err)
		}
		return FromRow(existing), false, nil
	}
	if err != nil {
		return Checkpoint{}, false, fmt.Errorf("store checkpoint: %w", err)
	}
	return FromRow(row), true, nil
}

// List returns checkpoints newest first. beforeSeq 0 means from the newest.
func (s *Service) List(ctx context.Context, envID uuid.UUID, beforeSeq int64, limit int) ([]Checkpoint, error) {
	var before *int64
	if beforeSeq > 0 {
		before = &beforeSeq
	}
	rows, err := store.New(s.Pool).ListCheckpoints(ctx, store.ListCheckpointsParams{
		EnvironmentID: envID, BeforeSeq: before, Lim: int32(limit), //nolint:gosec // limit is validated to 1-201 by the caller
	})
	if err != nil {
		return nil, err
	}
	out := make([]Checkpoint, len(rows))
	for i, r := range rows {
		out[i] = FromRow(r)
	}
	return out, nil
}

// RunAll checkpoints every environment whose head has moved past its newest
// checkpoint. A broken chain is logged and skipped; it never stops the rest.
func (s *Service) RunAll(ctx context.Context) {
	if s.Signer == nil {
		return
	}
	rows, err := store.New(s.Pool).EnvironmentsNeedingCheckpoint(ctx, s.Signer.KeyID())
	if err != nil {
		s.Log.ErrorContext(ctx, "checkpoint scan failed", "err", err)
		return
	}
	for _, r := range rows {
		if ctx.Err() != nil {
			return
		}
		_, _, err := s.Create(ctx, r.EnvironmentID)
		var broken *BrokenError
		switch {
		case errors.As(err, &broken):
			s.Log.ErrorContext(ctx, "chain verification failed; checkpoint not signed",
				"environment_id", r.EnvironmentID, "broken_seq", broken.Seq, "reason", broken.Reason)
		case err != nil:
			s.Log.ErrorContext(ctx, "checkpoint failed", "environment_id", r.EnvironmentID, "err", err)
		}
	}
}

// Loop runs RunAll and PublishPending every interval until ctx ends, and
// publishes right after a checkpoint is created on demand. The first
// checkpoint run waits one interval, so a restart loop cannot hammer the
// database; publishing catches up at start. interval 0 disables the timer.
func (s *Service) Loop(ctx context.Context, interval time.Duration) {
	if s.Signer == nil {
		return
	}
	var tick <-chan time.Time
	if interval > 0 {
		t := time.NewTicker(interval)
		defer t.Stop()
		tick = t.C
	}
	s.PublishPending(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			s.RunAll(ctx)
			s.PublishPending(ctx)
		case <-s.kickCh():
			s.PublishPending(ctx)
		}
	}
}

func (s *Service) countPublish(result string) {
	if s.Metrics != nil {
		s.Metrics.CheckpointPublish.WithLabelValues(result).Inc()
	}
}

// publishBatch bounds one run; the rest waits for the next tick.
const publishBatch = 200

// PublishPending copies the public key and every checkpoint not yet
// published to the Publisher. It stops at the first transport error (the
// destination is probably down) and retries on the next run. A conflict is
// logged and skipped, never overwritten.
func (s *Service) PublishPending(ctx context.Context) {
	if s.Publisher == nil || s.Signer == nil {
		return
	}
	target := s.Publisher.Target()
	if !s.keyPublished.Load() {
		if _, err := s.Publisher.PublishKey(ctx, s.Signer.KeyID(), s.Signer.PublicKey()); err != nil {
			s.publishFailed(ctx, err, "key_id", s.Signer.KeyID())
			return
		}
		s.keyPublished.Store(true)
	}
	q := store.New(s.Pool)
	rows, err := q.UnpublishedCheckpoints(ctx, store.UnpublishedCheckpointsParams{Target: target, Lim: publishBatch})
	if err != nil {
		s.Log.ErrorContext(ctx, "checkpoint publish scan failed", "err", err)
		return
	}
	for _, r := range rows {
		if ctx.Err() != nil {
			return
		}
		cp := FromRow(r)
		loc, err := s.Publisher.Publish(ctx, cp)
		if errors.Is(err, ErrConflict) {
			s.publishFailed(ctx, err, "environment_id", r.EnvironmentID, "seq", r.Seq)
			alert.Send(s.Alerts, alert.Alert{
				Key:   "publish_conflict:" + target + ":" + CheckpointPath(cp),
				Title: "checkpoint repository holds a different file (possible forgery)",
				Fields: [][2]string{{"target", target}, {"path", CheckpointPath(cp)},
					{"next step", "compare with git log in the repository; runbook: Publish checkpoints to GitHub"}},
			})
			continue
		}
		if err != nil {
			s.publishFailed(ctx, err, "environment_id", r.EnvironmentID, "seq", r.Seq)
			return
		}
		if err := q.InsertCheckpointPublication(ctx, store.InsertCheckpointPublicationParams{
			CheckpointID: r.ID, Target: target, Location: loc,
		}); err != nil {
			s.Log.ErrorContext(ctx, "record checkpoint publication failed", "err", err)
			return
		}
		s.countPublish("published")
	}
	s.failedPublishes.Store(0)
}

func (s *Service) publishFailed(ctx context.Context, err error, attrs ...any) {
	attrs = append(attrs, "target", s.Publisher.Target(), "err", err.Error())
	if errors.Is(err, ErrConflict) {
		s.countPublish("conflict")
		s.Log.ErrorContext(ctx, "checkpoint publish conflict: destination holds a different file; not overwritten", attrs...)
		return
	}
	s.countPublish("error")
	s.Log.WarnContext(ctx, "checkpoint publish failed; will retry", attrs...)
	if n := s.failedPublishes.Add(1); n >= publishFailingAfter {
		alert.Send(s.Alerts, alert.Alert{
			Key:   "publish_failing:" + s.Publisher.Target(),
			Title: fmt.Sprintf("checkpoints are not reaching GitHub (%d runs in a row)", n),
			Fields: [][2]string{{"target", s.Publisher.Target()}, {"last error", err.Error()},
				{"next step", "runbook: Publish checkpoints to GitHub (token expired?)"}},
		})
	}
}
