package fx

type Covered struct{ OnX func() }
type Exempt struct{ OnY func(int) }
type Plain struct{ N int }
