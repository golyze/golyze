package pkg

type logger struct{}

func (logger) kv(args ...string) { //@ fact(args, "needs even elements")
	if len(args)%2 != 0 {
		panic("odd")
	}
}

func kv(msg string, args ...string) { //@ fact(args, "needs even elements")
	if len(args)%2 != 0 {
		panic("odd")
	}
}

func slice(args []string) { //@ fact(args, "needs even elements")
	if len(args)%2 != 0 {
		panic("odd")
	}
}

func two() (string, string) { return "", "" }

func three() (string, string, string) { return "", "", "" }

func fn(l logger) {
	defer kv("", "a") //@ diag(re`variadic argument "args".+ but has 1 elements`)
	defer kv("", "a", "b")
	go kv("", "a") //@ diag(re`variadic argument "args".+ but has 1 elements`)
	go kv("", "a", "b")
	defer l.kv("a")            //@ diag(re`variadic argument "args".+ but has 1 elements`)
	go l.kv("a")               //@ diag(re`variadic argument "args".+ but has 1 elements`)
	defer slice([]string{"a"}) //@ diag(re`argument "args".+ but has 1 elements`)
	defer (kv)("", "a")        //@ diag(re`variadic argument "args".+ but has 1 elements`)

	// The arguments are those of the call in the parentheses.
	kv(two())        //@ diag(re`variadic argument "args".+ but has 1 elements`)
	defer kv(two())  //@ diag(re`variadic argument "args".+ but has 1 elements`)
	go l.kv(three()) //@ diag(re`variadic argument "args".+ but has 3 elements`)
	kv(three())

	logger.kv(l, "a")       //@ diag(re`variadic argument "args".+ but has 1 elements`)
	defer logger.kv(l, "a") //@ diag(re`variadic argument "args".+ but has 1 elements`)
	f := kv
	defer f("", "a") //@ diag(re`variadic argument "args".+ but has 1 elements`)
	defer func(args ...string) {}("a")
}
