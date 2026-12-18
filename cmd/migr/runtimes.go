package main

import (
	"github.com/tosunlab/migr/internal/runtime"
	"github.com/tosunlab/migr/internal/runtime/golang"
	"github.com/tosunlab/migr/internal/runtime/node"
	"github.com/tosunlab/migr/internal/runtime/python"
)

// runtimes builds the registry of languages this binary can run, refusing a name registered twice.
func runtimes() (*runtime.Registry, error) {
	registry := runtime.NewRegistry()

	if err := registry.Register(golang.Name, golang.New); err != nil {
		return nil, err
	}

	if err := registry.Register(node.Name, node.New); err != nil {
		return nil, err
	}

	if err := registry.Register(python.Name, python.New); err != nil {
		return nil, err
	}

	return registry, nil
}
