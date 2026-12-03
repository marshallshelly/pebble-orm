package registry

import (
	"reflect"
	"testing"
)

type User struct {
	ID    string `po:"id,primaryKey,uuid"`
	Name  string `po:"name,varchar(255),notNull"`
	Email string `po:"email,varchar(320),unique,notNull"`
}

type Product struct {
	ID    int64  `po:"id,primaryKey,bigserial"`
	Title string `po:"title,text,notNull"`
}

func TestRegistry_Register(t *testing.T) {
	Clear()

	t.Run("register new model", func(t *testing.T) {
		err := Register(User{})
		if err != nil {
			t.Fatalf("Register failed: %v", err)
		}

		if !has(reflect.TypeFor[User]()) {
			t.Error("expected model to be registered")
		}
	})

	t.Run("register duplicate model", func(t *testing.T) {
		err := Register(User{})
		if err != nil {
			t.Fatalf("First register failed: %v", err)
		}

		// Should not error on duplicate registration
		err = Register(User{})
		if err != nil {
			t.Errorf("Duplicate register failed: %v", err)
		}
	})

	t.Run("register pointer model", func(t *testing.T) {
		err := Register(&User{})
		if err != nil {
			t.Fatalf("Register with pointer failed: %v", err)
		}

		// Should dereference and register the underlying type
		if !has(reflect.TypeFor[User]()) {
			t.Error("expected model to be registered")
		}
	})

	t.Run("register invalid type", func(t *testing.T) {
		err := Register("not a struct")
		if err == nil {
			t.Error("expected error for non-struct type")
		}
	})
}

func TestRegistry_Get(t *testing.T) {
	Clear()

	t.Run("get registered model", func(t *testing.T) {
		if err := Register(User{}); err != nil {
			t.Fatalf("Register failed: %v", err)
		}

		table, err := Get(reflect.TypeFor[User]())
		if err != nil {
			t.Fatalf("Get failed: %v", err)
		}

		if table.Name != "user" {
			t.Errorf("expected table name 'user', got '%s'", table.Name)
		}
	})

	t.Run("get unregistered model", func(t *testing.T) {
		_, err := Get(reflect.TypeFor[Product]())
		if err == nil {
			t.Error("expected error for unregistered model")
		}
	})

	t.Run("get with pointer type", func(t *testing.T) {
		if err := Register(User{}); err != nil {
			t.Fatalf("Register failed: %v", err)
		}

		table, err := Get(reflect.TypeFor[*User]())
		if err != nil {
			t.Fatalf("Get with pointer failed: %v", err)
		}

		if table.Name != "user" {
			t.Errorf("expected table name 'user', got '%s'", table.Name)
		}
	})
}

func TestRegistry_GetByName(t *testing.T) {
	Clear()
	if err := Register(User{}); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	t.Run("get by existing name", func(t *testing.T) {
		table, err := GetByName("user")
		if err != nil {
			t.Fatalf("GetByName failed: %v", err)
		}

		if table.Name != "user" {
			t.Errorf("expected table name 'user', got '%s'", table.Name)
		}
	})

	t.Run("get by non-existing name", func(t *testing.T) {
		_, err := GetByName("nonexistent")
		if err == nil {
			t.Error("expected error for non-existent table")
		}
	})
}

func TestRegistry_GetOrRegister(t *testing.T) {
	Clear()

	t.Run("get or register unregistered model", func(t *testing.T) {
		table, err := GetOrRegister(User{})
		if err != nil {
			t.Fatalf("GetOrRegister failed: %v", err)
		}

		if table.Name != "user" {
			t.Errorf("expected table name 'user', got '%s'", table.Name)
		}

		if !has(reflect.TypeFor[User]()) {
			t.Error("expected model to be registered")
		}
	})

	t.Run("get or register already registered model", func(t *testing.T) {
		if err := Register(Product{}); err != nil {
			t.Fatalf("Register failed: %v", err)
		}

		table1, _ := GetOrRegister(Product{})
		table2, _ := GetOrRegister(Product{})

		// Should return the same instance
		if table1 != table2 {
			t.Error("expected same table instance")
		}
	})
}

func TestRegistry_AllTables(t *testing.T) {
	Clear()

	t.Run("empty registry", func(t *testing.T) {
		tables := AllTables()
		if len(tables) != 0 {
			t.Errorf("expected 0 tables, got %d", len(tables))
		}
	})

	t.Run("with registered models", func(t *testing.T) {
		if err := Register(User{}); err != nil {
			t.Fatalf("Register User failed: %v", err)
		}
		if err := Register(Product{}); err != nil {
			t.Fatalf("Register Product failed: %v", err)
		}

		tables := AllTables()
		if len(tables) != 2 {
			t.Errorf("expected 2 tables, got %d", len(tables))
		}
	})
}

func TestRegistry_AllTablesByName(t *testing.T) {
	Clear()
	if err := Register(User{}); err != nil {
		t.Fatalf("Register User failed: %v", err)
	}
	if err := Register(Product{}); err != nil {
		t.Fatalf("Register Product failed: %v", err)
	}

	nameMap := AllTables()
	if len(nameMap) != 2 {
		t.Errorf("expected 2 table names, got %d", len(nameMap))
	}

	if nameMap["user"] == nil {
		t.Error("expected 'user' table name")
	}

	if nameMap["product"] == nil {
		t.Error("expected 'product' table name")
	}
}

func TestRegistry_Clear(t *testing.T) {
	Clear()
	if err := Register(User{}); err != nil {
		t.Fatalf("Register User failed: %v", err)
	}
	if err := Register(Product{}); err != nil {
		t.Fatalf("Register Product failed: %v", err)
	}

	if len(AllTables()) != 2 {
		t.Fatal("expected 2 registered models")
	}

	Clear()

	if len(AllTables()) != 0 {
		t.Error("expected 0 models after clear")
	}

	if has(reflect.TypeFor[User]()) {
		t.Error("expected user model to be cleared")
	}
}

func TestRegistry_Has(t *testing.T) {
	Clear()
	if err := Register(User{}); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	if !has(reflect.TypeFor[User]()) {
		t.Error("expected Has to return true for registered model")
	}

	if has(reflect.TypeFor[Product]()) {
		t.Error("expected Has to return false for unregistered model")
	}
}

func TestRegistry_HasTable(t *testing.T) {
	Clear()
	if err := Register(User{}); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	if !hasTable("user") {
		t.Error("expected HasTable to return true for registered table")
	}

	if hasTable("product") {
		t.Error("expected HasTable to return false for unregistered table")
	}
}

func TestGlobalRegistry(t *testing.T) {
	// Clear global registry first
	Clear()

	t.Run("global register", func(t *testing.T) {
		err := Register(User{})
		if err != nil {
			t.Fatalf("Register failed: %v", err)
		}

		table, err := Get(reflect.TypeFor[User]())
		if err != nil {
			t.Fatalf("Get failed: %v", err)
		}

		if table.Name != "user" {
			t.Errorf("expected table name 'user', got '%s'", table.Name)
		}
	})

	t.Run("global get by name", func(t *testing.T) {
		table, err := GetByName("user")
		if err != nil {
			t.Fatalf("GetByName failed: %v", err)
		}

		if table.Name != "user" {
			t.Errorf("expected table name 'user', got '%s'", table.Name)
		}
	})

	t.Run("global all", func(t *testing.T) {
		tables := AllTables()
		if len(tables) == 0 {
			t.Error("expected at least one table")
		}
	})

	// Clean up
	Clear()
}

func has(t reflect.Type) bool {
	_, err := Get(t)
	return err == nil
}

func hasTable(name string) bool {
	_, err := GetByName(name)
	return err == nil
}
