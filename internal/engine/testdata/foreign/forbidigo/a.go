package forbidigo

import "fmt"

func F() {
	fmt.Println() //permit:fmt.Println
	fmt.Println() // permit:fmt.Println
}
