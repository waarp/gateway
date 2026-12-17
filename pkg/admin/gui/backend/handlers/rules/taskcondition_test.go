package rules

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/model"
	"code.waarp.fr/apps/gateway/gateway/pkg/tasks"
)

// A condition without a character the page escapes: the tests read it as it
// is in the page.
const shownCondition = "#FILESIZE# == 1000"

// The box "No condition", ticked or not, as the page renders it.
const (
	noConditionTicked   = `<input type="checkbox" id="condition_none" name="condition_none" value="true" checked`
	noConditionUnticked = `<input type="checkbox" id="condition_none" name="condition_none" value="true" data-switch`
)

func (s *suite) conditionalTask(t *testing.T, condition string) {
	t.Helper()

	require.NoError(t, s.db.Insert(&model.Task{
		RuleID: s.orders.ID, Chain: model.ChainPre, Type: tasks.Copy, Args: map[string]string{"path": "/a"},
		Condition: condition,
	}).Run())
}

// editTask posts the page of the first task before the transfer of
// "commandes", with the version of its chain as the tab shows it now.
func (s *suite) editTask(t *testing.T, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	return s.post(t, permWrite, s.at(t, s.orders, model.ChainPre, "pre", 0, "/edit"), form)
}

func TestTaskFormHoldsTheCondition(t *testing.T) {
	t.Parallel()

	t.Run("Given the page of a new task", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		body := s.get(t, permWrite, path(s.orders, "/tasks/pre/new")+"?type=COPY").Body.String()
		indexes(t, body, `<details class="w-card w-card--fold rules-condition" open>`, "Condition d",
			noConditionTicked, `data-switch="condition_none"`, "Sans condition", "s&#39;exécute à chaque transfert",
			`data-case="off" data-of="condition_none"`,
			`<textarea class="w-textarea w-mono" id="condition" name="condition"`, `data-vars="vars-list"`, "required",
			`aria-describedby="condition-h"`, "></textarea>", `id="condition-h"`)
	})

	t.Run("Given the page of a task which has a condition", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)
		s.conditionalTask(t, shownCondition)

		body := s.get(t, permWrite, s.at(t, s.orders, model.ChainPre, "pre", 0, "/edit")).Body.String()
		indexes(t, body, `<details class="w-card w-card--fold rules-condition" open>`, noConditionUnticked,
			`name="condition"`, ">"+shownCondition+"</textarea>")
	})

	t.Run("Given the type chosen without JavaScript, a condition typed", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		body := s.get(t, permWrite, path(s.orders, "/tasks/pre/new")+"?type=COPY&condition="+
			url.QueryEscape(shownCondition)).Body.String()
		indexes(t, body, noConditionUnticked, ">"+shownCondition+"</textarea>")
	})

	t.Run("Given the type chosen without JavaScript, the box ticked", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		body := s.get(t, permWrite, path(s.orders, "/tasks/pre/new")+"?type=COPY&condition_none=true&condition="+
			url.QueryEscape(shownCondition)).Body.String()
		indexes(t, body, noConditionTicked, ">"+shownCondition+"</textarea>")
	})
}

func TestTaskFormSavesTheCondition(t *testing.T) {
	t.Parallel()

	t.Run("When a task is added with a condition", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		rec := s.post(t, permWrite, path(s.orders, "/tasks/pre/new"), url.Values{
			"type": {"COPY"}, "copy.path": {"/a"}, "condition": {"  " + shownCondition + " \r\n"},
		})
		require.Equal(t, http.StatusSeeOther, rec.Code)

		got := s.chain(t, s.orders, model.ChainPre)
		require.Len(t, got, 1)
		assert.Equal(t, shownCondition, got[0].Condition, "without the spaces around it")
	})

	t.Run("When a task is added with its box ticked", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		rec := s.post(t, permWrite, path(s.orders, "/tasks/pre/new"), url.Values{
			"type": {"COPY"}, "copy.path": {"/a"}, "condition_none": {"true"}, "condition": {shownCondition},
		})
		require.Equal(t, http.StatusSeeOther, rec.Code)
		assert.Empty(t, s.chain(t, s.orders, model.ChainPre)[0].Condition,
			"the box wins over a text a browser without JavaScript sends")
	})

	t.Run("When a task is saved with the condition its page shows", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)
		s.conditionalTask(t, shownCondition)

		rec := s.editTask(t, url.Values{"copy.path": {"/b"}, "condition": {shownCondition}})
		require.Equal(t, http.StatusSeeOther, rec.Code)

		got := s.chain(t, s.orders, model.ChainPre)
		require.Len(t, got, 1)
		assert.Equal(t, "/b", got[0].Args["path"])
		assert.Equal(t, shownCondition, got[0].Condition)
	})

	t.Run("When a task is saved with another condition, then with its box ticked", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)
		s.conditionalTask(t, shownCondition)

		const other = "#FILESIZE# == 2000"

		require.Equal(t, http.StatusSeeOther, s.editTask(t, url.Values{"copy.path": {"/a"}, "condition": {other}}).Code)
		assert.Equal(t, other, s.chain(t, s.orders, model.ChainPre)[0].Condition)

		require.Equal(t, http.StatusSeeOther, s.editTask(t, url.Values{
			"copy.path": {"/a"}, "condition_none": {"true"},
		}).Code)
		assert.Empty(t, s.chain(t, s.orders, model.ChainPre)[0].Condition, "the box ticked removes the condition")
	})

	t.Run("When a task is saved by a form which does not send its condition", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)
		s.conditionalTask(t, shownCondition)

		require.Equal(t, http.StatusSeeOther, s.editTask(t, url.Values{"copy.path": {"/b"}}).Code)

		got := s.chain(t, s.orders, model.ChainPre)
		assert.Equal(t, "/b", got[0].Args["path"])
		assert.Equal(t, shownCondition, got[0].Condition, "a form which does not send the condition does not remove it")
	})

	t.Run("When a condition written on several lines comes back from a browser", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		const stored = "#TRUEFILENAME# != `a\nb`"

		s.conditionalTask(t, stored)

		// A browser sends a text area with CRLF line ends.
		rec := s.editTask(t, url.Values{"copy.path": {"/b"}, "condition": {strings.ReplaceAll(stored, "\n", "\r\n")}})
		require.Equal(t, http.StatusSeeOther, rec.Code)
		assert.Equal(t, stored, s.chain(t, s.orders, model.ChainPre)[0].Condition, "a condition not touched is kept")
	})
}

func TestTaskFormRefusesACondition(t *testing.T) {
	t.Parallel()

	t.Run("When the gateway cannot read it", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)
		s.conditionalTask(t, shownCondition)

		const typed = "#FILESIZE# == "

		rec := s.editTask(t, url.Values{"copy.path": {"/b"}, "condition": {typed + "nowhere"}})
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)

		indexes(t, rec.Body.String(), noConditionUnticked, `<div class="w-field is-invalid">`,
			`name="condition"`, `aria-invalid="true"`, ">"+typed+"nowhere</textarea>", `id="condition-h"`,
			"La passerelle refuse la condition")

		got := s.chain(t, s.orders, model.ChainPre)
		assert.Equal(t, "/a", got[0].Args["path"], "nothing is saved")
		assert.Equal(t, shownCondition, got[0].Condition)
	})

	t.Run("When its box is unticked and it is empty", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)

		rec := s.post(t, permWrite, path(s.orders, "/tasks/pre/new"), url.Values{
			"type": {"COPY"}, "copy.path": {"/a"}, "condition": {" \r\n"},
		})
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		indexes(t, rec.Body.String(), noConditionUnticked, `<div class="w-field is-invalid">`, `name="condition"`,
			"Saisissez la condition, ou cochez « Sans condition ».")
		assert.Empty(t, s.chain(t, s.orders, model.ChainPre), "nothing is saved")
	})

	t.Run("When another field is refused", func(t *testing.T) {
		t.Parallel()

		s := newSuite(t)
		s.fixtures(t)
		s.conditionalTask(t, shownCondition)

		const other = "#FILESIZE# == 2000"

		rec := s.editTask(t, url.Values{"copy.path": {""}, "condition": {other}})
		require.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		indexes(t, rec.Body.String(), noConditionUnticked, ">"+other+"</textarea>")
		assert.Equal(t, shownCondition, s.chain(t, s.orders, model.ChainPre)[0].Condition, "nothing is saved")
	})
}

func TestTasksTabTellsTheConditionalTasks(t *testing.T) {
	t.Parallel()

	s := newSuite(t)
	s.fixtures(t)
	s.taskFixtures(t)
	s.conditionalTask(t, shownCondition)

	body := s.get(t, permRead, path(s.orders, "/tasks")).Body.String()
	indexes(t, body, `<span class="w-badge w-badge--neutral rules-conditional">Sous condition</span>`,
		`<dl class="rules-args"><dt>Condition d`, `<span class="rules-value">`+shownCondition+`</span>`,
		"<dt>Dossier de destination")
	assert.Equal(t, 1, strings.Count(body, "rules-conditional"), "the tasks without a condition say nothing")

	confirm := s.get(t, permWrite, s.at(t, s.orders, model.ChainPre, "pre", 0, "/delete")).Body.String()
	indexes(t, confirm, `<dl class="rules-args"><dt>Condition d`, shownCondition, "<dt>Dossier de destination")
}
