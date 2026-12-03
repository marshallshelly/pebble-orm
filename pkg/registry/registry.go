// Package registry holds the table metadata of every model, keyed by Go type
// and by table name. Query builders register a model on first use.
package registry

import (
	"fmt"
	"maps"
	"reflect"
	"sync"

	"github.com/marshallshelly/pebble-orm/pkg/schema"
)

var (
	mu     sync.RWMutex
	tables = map[reflect.Type]*schema.TableMetadata{}
	names  = map[string]*schema.TableMetadata{}
)

func structType(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// Register parses model's struct tags and stores the result. Registering a
// type again does nothing.
func Register(model any) error {
	_, err := GetOrRegister(model)
	return err
}

// GetOrRegister returns model's metadata, parsing it on first use.
func GetOrRegister(model any) (*schema.TableMetadata, error) {
	t := structType(reflect.TypeOf(model))
	mu.RLock()
	table, ok := tables[t]
	mu.RUnlock()
	if ok {
		return table, nil
	}

	mu.Lock()
	defer mu.Unlock()
	if table, ok := tables[t]; ok {
		return table, nil
	}
	table, err := schema.Parse(t)
	if err != nil {
		return nil, fmt.Errorf("failed to parse model %s: %w", t.Name(), err)
	}
	tables[t] = table
	names[table.Name] = table
	return table, nil
}

// RegisterMetadata stores metadata built without a Go type, as the CLI does
// from source files. The first table registered under a name wins.
func RegisterMetadata(table *schema.TableMetadata) error {
	mu.Lock()
	defer mu.Unlock()
	if _, ok := names[table.Name]; ok {
		return nil
	}
	if table.GoType != nil {
		tables[table.GoType] = table
	}
	names[table.Name] = table
	return nil
}

// Get returns the metadata of a registered model type.
func Get(modelType reflect.Type) (*schema.TableMetadata, error) {
	t := structType(modelType)
	mu.RLock()
	table, ok := tables[t]
	mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("model type %s not registered", t.Name())
	}
	return table, nil
}

// GetByName returns the metadata registered under a table name.
func GetByName(tableName string) (*schema.TableMetadata, error) {
	mu.RLock()
	table, ok := names[tableName]
	mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("table %s not registered", tableName)
	}
	return table, nil
}

// AllTables returns every registered table by name.
func AllTables() map[string]*schema.TableMetadata {
	mu.RLock()
	defer mu.RUnlock()
	return maps.Clone(names)
}

// Clear forgets every registered model.
func Clear() {
	mu.Lock()
	defer mu.Unlock()
	clear(tables)
	clear(names)
}
