// Command proy vigila el estado de tus repositorios git. Sin lógica: delega en
// internal/cli.
package main

import (
	"os"

	"github.com/AdrianMP-02/proy/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))
}
