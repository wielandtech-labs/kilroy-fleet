// SPDX-License-Identifier: AGPL-3.0-or-later

// Package jobs runs background jobs with River, which keeps its queue in Postgres.
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
)

const (
	maxWorkers = 10
	retryDelay = time.Second

	// Running jobs get softStop to finish, then hardStop to notice that they were
	// cancelled. River runs a cancelled job again later.
	softStop = 5 * time.Second
	hardStop = 2 * time.Second

	// A job that was running when the server crashed runs again after this time, or after its
	// own Timeout if that is longer. No job may take longer than River's usual minute without
	// saying so in Timeout.
	rescueAfter = 2 * time.Minute
)

// WebhookQueue is for jobs that wait for the servers of others.
const WebhookQueue = "webhooks"

// Worker is the code for one kind of job. Make one with Work or Every.
type Worker func(*river.Config)

// Work wraps a River worker for New.
func Work[T river.JobArgs](w river.Worker[T]) Worker {
	return func(cfg *river.Config) { river.AddWorker(cfg.Workers, w) }
}

// Every is Work for a job that also runs by itself, once the server has started and then at
// each interval. It must be safe to run more often, because every start counts.
func Every[T river.JobArgs](interval time.Duration, w river.Worker[T], args T) Worker {
	return func(cfg *river.Config) {
		river.AddWorker(cfg.Workers, w)
		cfg.PeriodicJobs = append(cfg.PeriodicJobs, river.NewPeriodicJob(
			river.PeriodicInterval(interval),
			func() (river.JobArgs, *river.InsertOpts) { return args, nil },
			&river.PeriodicJobOpts{RunOnStart: true},
		))
	}
}

// Watch calls done after every run of a job, with the job's kind and its error or nil.
func Watch(done func(kind string, err error)) Worker {
	return func(cfg *river.Config) {
		cfg.Middleware = append(cfg.Middleware, river.WorkerMiddlewareFunc(
			func(ctx context.Context, job *rivertype.JobRow, work func(context.Context) error) error {
				err := work(ctx)
				done(job.Kind, err)
				return err
			}))
	}
}

// Client adds jobs to the queue and works them. Use InsertTx to add a job in the same
// transaction as the change that needs it.
type Client struct {
	*river.Client[pgx.Tx]
	logger *slog.Logger
	works  bool
}

// New returns a client that works the given kinds of job once Run is called.
func New(pool *pgxpool.Pool, logger *slog.Logger, workers ...Worker) (*Client, error) {
	cfg := &river.Config{
		Logger:          logger,
		SoftStopTimeout: softStop,
		// Rebuilding indexes takes the tables' owner, which the server's role is not.
		ReindexerIndexNames:  []string{},
		RescueStuckJobsAfter: rescueAfter,
	}
	if len(workers) > 0 { // River refuses to start without any
		cfg.Queues = map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: maxWorkers}, WebhookQueue: {MaxWorkers: maxWorkers},
		}
		cfg.Workers = river.NewWorkers()
		for _, add := range workers {
			add(cfg)
		}
	}
	client, err := river.NewClient(riverpgxv5.New(pool), cfg)
	if err != nil {
		return nil, fmt.Errorf("set up background jobs: %w", err)
	}
	return &Client{Client: client, logger: logger, works: len(workers) > 0}, nil
}

// Run works jobs until ctx is done, then lets running jobs finish. It starts once
// ready returns nil, so the server can start before the database is migrated.
func (c *Client) Run(ctx context.Context, ready func(context.Context) error) error {
	if !c.works {
		return nil
	}
	for {
		err := ready(ctx)
		if err == nil {
			// Not ctx itself: cancelling that would cut running jobs short.
			err = c.Start(context.WithoutCancel(ctx))
		}
		if err == nil {
			break
		}
		c.logger.DebugContext(ctx, "background jobs are waiting", "error", err)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(retryDelay):
		}
	}
	c.logger.InfoContext(ctx, "background jobs started")

	<-ctx.Done()
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), softStop+hardStop)
	defer cancel()
	if err := c.Stop(stopCtx); err != nil && !errors.Is(err, context.Canceled) {
		return fmt.Errorf("stop background jobs: %w", err)
	}
	return nil
}
