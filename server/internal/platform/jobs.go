package platform

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Job is work that has to happen about once a day, such as clearing out expired codes.
type Job struct {
	Name  string
	Every time.Duration
	DB    *pgxpool.Pool // the database user of the part that owns it
	Run   func(ctx context.Context) error
}

// Jobs runs them. On a free plan the server sleeps when nobody uses it, so a job can't rely on a
// time of day: whenever the server is awake, it does what is overdue.
type Jobs struct {
	Log  *slog.Logger
	List []Job
}

// Loop looks for overdue jobs shortly after the start and then every half hour, until ctx ends.
func (j *Jobs) Loop(ctx context.Context, wait *sync.WaitGroup) {
	defer wait.Done()
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			j.RunDue(ctx)
			timer.Reset(30 * time.Minute)
		}
	}
}

// RunDue runs every job whose last success is too long ago.
func (j *Jobs) RunDue(ctx context.Context) {
	for _, job := range j.List {
		if err := j.runIfDue(ctx, job); err != nil {
			j.Log.Error("job failed", "job", job.Name, "why", SafeError(err))
		}
	}
}

func (j *Jobs) runIfDue(ctx context.Context, job Job) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	// The lock lives as long as this transaction, so two copies of the server never run a job twice.
	return InTransaction(ctx, job.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL idle_in_transaction_session_timeout = 0`); err != nil {
			return err
		}
		var mine bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext('job:' || $1))`, job.Name).Scan(&mine); err != nil || !mine {
			return err
		}
		var due bool
		err := tx.QueryRow(ctx, `SELECT coalesce((SELECT last_ok_at FROM platform.job_run WHERE job = $1), '-infinity') < now() - $2::interval`,
			job.Name, job.Every).Scan(&due)
		if err != nil || !due {
			return err
		}
		start := time.Now()
		problem := job.Run(ctx)
		if problem != nil {
			_, err = tx.Exec(ctx, `INSERT INTO platform.job_run (job, last_error) VALUES ($1, $2)
				ON CONFLICT (job) DO UPDATE SET last_error = $2`, job.Name, SafeError(problem))
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO platform.job_run (job, last_ok_at) VALUES ($1, now())
				ON CONFLICT (job) DO UPDATE SET last_ok_at = now(), last_error = NULL`, job.Name)
			j.Log.Info("job done", "job", job.Name, "ms", time.Since(start).Milliseconds())
		}
		if err != nil {
			return err
		}
		if problem != nil {
			j.Log.Error("job failed", "job", job.Name, "why", SafeError(problem))
		}
		return nil
	})
}
