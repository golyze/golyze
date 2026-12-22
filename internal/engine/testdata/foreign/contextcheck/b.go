package contextcheck

import "context"

func F(ctx context.Context) {
	start()
	open()
}
