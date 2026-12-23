// Command broken is an agent that names its version and then does not serve,
// which the program it replaced has to notice (spec §15.4).
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-version" {
		fmt.Println("v1.2.0")
	}
}
