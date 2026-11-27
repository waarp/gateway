package rules

import (
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/locale"
	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	_ "code.waarp.fr/apps/gateway/gateway/pkg/tasks" // registers the task types
	"code.waarp.fr/apps/gateway/gateway/pkg/utils"
)

// jsonArgs are the arguments a task reads from its structure: the JSON names
// of its fields, those of its embedded structures included.
func jsonArgs(typ reflect.Type) []string {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}

	if typ.Kind() != reflect.Struct {
		return nil
	}

	var names []string

	for field := range typ.Fields() {
		if field.Anonymous {
			names = append(names, jsonArgs(field.Type)...)

			continue
		}

		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name != "" && name != "-" {
			names = append(names, name)
		}
	}

	return names
}

func argNames(spec *taskSpec) []string {
	names := make([]string, 0, utils.Count(spec.args()))
	for arg := range spec.args() {
		names = append(names, arg.Name)
	}

	return names
}

// The description of the tasks is the single source of their forms: it must
// hold every type the product knows, exactly the arguments each task reads,
// and the texts of the catalogue; TestTaskSpecsRequired checks what each task
// requires against the product.
// The cards hold the arguments of a type, so each one has its place in a card
// of its page; it must have one only. A dependent argument, and a dependent
// card, depend on an argument of their type.
func TestTaskSpecGroups(t *testing.T) {
	t.Parallel()

	for spec := range allSpecs() {
		placed := map[string]int{}

		for arg := range spec.args() {
			placed[arg.Name]++
		}

		for arg := range spec.args() {
			assert.Equal(t, 1, placed[arg.Name], "%s: %s has one place", spec.Type, arg.Name)

			if arg.When != nil {
				assert.GreaterOrEqual(t, spec.arg(arg.When.Arg), 0, "%s: %s depends on an argument of its type",
					spec.Type, arg.Name)
			}
		}

		for j := range spec.Groups {
			card := &spec.Groups[j]

			if card.When != nil {
				assert.GreaterOrEqual(t, spec.arg(card.When.Arg), 0, "%s: the card %q depends on an argument of its type",
					spec.Type, card.Title)
			}

			assert.NotEmpty(t, card.Args, "%s: the card %q has arguments", spec.Type, card.Title)
		}
	}
}

func TestTaskSpecs(t *testing.T) {
	t.Parallel()

	t.Run("Given the types the product registers", func(t *testing.T) {
		t.Parallel()

		for typ := range model.ValidTasks {
			assert.NotNil(t, specOf(typ), "the type %s has its description", typ)
		}

		assert.Equal(t, len(model.ValidTasks), utils.Count(allSpecs()), "no description of a type the product does not know")

		for i := range taskSpecs {
			assert.NotEmpty(t, taskSpecs[i].Tasks, "the family %s has tasks", taskSpecs[i].Name)
		}
	})

	t.Run("Given the tasks that read their arguments from a structure", func(t *testing.T) {
		t.Parallel()

		for spec := range allSpecs() {
			names := jsonArgs(reflect.TypeOf(model.ValidTasks[spec.Type]()))

			if len(names) == 0 {
				continue
			}

			assert.ElementsMatch(t, names, argNames(spec), "the arguments of %s", spec.Type)
		}
	})

	t.Run("Given the catalogue", func(t *testing.T) {
		t.Parallel()

		catalog, err := locale.LoadCatalog()
		require.NoError(t, err)

		for i := range taskSpecs {
			family := taskSpecs[i].Name
			assert.True(t, catalog.Has(taskTypesPrefix+"family."+family), "the family %s has its title", family)
		}

		for spec := range allSpecs() {
			keys := []string{taskTypesPrefix + spec.Slug + ".label", taskTypesPrefix + spec.Slug + ".text"}

			for arg := range spec.args() {
				keys = append(keys, argKey(spec, arg.Name, "label"), argKey(spec, arg.Name, "hint"))

				if arg.None != "" {
					keys = append(keys, arg.None)
				}

				if arg.Choices != nil {
					for _, c := range arg.Choices() {
						if c.Key != "" {
							keys = append(keys, c.Key)
						}
					}
				}
			}

			for _, key := range keys {
				assert.True(t, catalog.Has(key), "the catalogue has %q", key)
			}
		}
	})
}
