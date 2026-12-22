package nilerr

func F(f func() error) error {
	if err := f(); err != nil {
		//lint:ignore nilerr the error does not matter
		return nil
	}
	if err := f(); err != nil {
		return nil
	}
	return nil
}
