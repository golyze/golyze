package revive

//revive:disable:exported
type A struct{}

//revive:enable:exported

type B struct{}

type C struct{} //revive:disable-line:exported a reason

//revive:disable-next-line
type D struct{ User_id int }

// revive:disable
type E struct{ User_id int }
