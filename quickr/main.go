// Command quickr runs R as the agent does.
package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"os"
)

func main() {
	found, _ := filepath.Glob(`C:\Program Files\R\R-*\bin\R.exe`)
	fmt.Println(found)
	r := found[len(found)-1]
	check := `quit(status = !requireNamespace("IRkernel", quietly = TRUE))`
	add := `need = c("IRkernel", unlist(tools::package_dependencies("IRkernel", recursive = TRUE))); for (try in 1:2) install.packages(setdiff(need, rownames(installed.packages())), lib = .Library); ` + check
	os.Setenv("R_PROFILE", `C:\Rprofile.site`)
	_ = os.WriteFile(`C:\Rprofile.site`, []byte(`options(repos = c(CRAN = "https://cloud.r-project.org"))`), 0o600)
	run := func(what, e string) {
		out, err := exec.Command(r, "--no-echo", "-e", e).CombinedOutput()
		fmt.Printf("== %s: %v\n%s\n", what, err, out[max(0, len(out)-600):])
	}
	run("check", check)
	run("add", add)
	run("check", check)
	fmt.Println("gone:", os.Rename(filepath.Join(filepath.Dir(filepath.Dir(r)), "library", "fastmap"), `C:\fastmap`))
	run("check", check)
	run("the old way", `install.packages("IRkernel", lib = .Library)`)
	run("check", check)
	run("add", add)
	run("check", check)
}
