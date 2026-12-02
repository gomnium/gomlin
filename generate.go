//go:build ignore

package main

import (
	"github.com/gomnium/gomnium/orm/generate"
	"log"
)

func main() {
	err := generate.Generate(generate.Options{Source: "internal/model/run.go", SchemaTarget: "internal/model/schema", EntTarget: "internal/model/ent", EntPackage: "github.com/gomnium/gomlin/internal/model/ent", Output: "internal/model/orm_gen.go"})
	if err != nil {
		log.Fatal(err)
	}
}
