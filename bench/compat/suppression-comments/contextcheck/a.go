package contextcheck

import "context"

//nolint:contextcheck // starts a background job
func start() { run(context.Background()) }

// @contextcheck(req_has_ctx) keeps its meaning.
func run(ctx context.Context) { <-ctx.Done() }

func open() { run(context.Background()) }
