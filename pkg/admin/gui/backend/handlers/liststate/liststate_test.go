package liststate

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"code.waarp.fr/apps/gateway/gateway/pkg/admin/gui/backend/common"
)

// stubFilters keeps one parameter "kind" among two values.
type stubFilters struct{ Kind string }

func (f *stubFilters) Values() url.Values {
	if f.Kind == "" {
		return url.Values{}
	}

	return url.Values{"kind": {f.Kind}}
}

func (f *stubFilters) Count() int {
	if f.Kind == "" {
		return 0
	}

	return 1
}

// stubKinds keeps the parameter "kind" with every value given.
type stubKinds struct{ Kinds []string }

func (f *stubKinds) Values() url.Values {
	if len(f.Kinds) == 0 {
		return url.Values{}
	}

	return url.Values{"kind": f.Kinds}
}

func (f *stubKinds) Count() int { return len(f.Kinds) }

// The form of the list foot carries every value of a filter of several
// values, on a list page as on the tab of a sheet.
func TestPagerHiddenKeepsEveryValue(t *testing.T) {
	t.Parallel()

	spec := &Spec{
		Path: "/things", Cookie: "webui_things_list", Sorts: []string{"name"}, Sizes: []int{10, 25},
		ParseFilters: func(v url.Values) Filters { return &stubKinds{Kinds: v["kind"]} },
		FilterParams: []string{"kind"},
	}

	q := spec.Parse(url.Values{"kind": {"a", "b"}, "size": {"25"}})
	assert.Equal(t, url.Values{"kind": {"a", "b"}}, q.PagerHidden(), "the rows per page are set by the foot itself")

	props := (&Pager{}).Props(q.PagerHidden(), []int{10, 25}, 25)
	assert.Equal(t, []string{"a", "b"}, props.HiddenValues["kind"])

	list := NewTabList("/webui/things/1", q, "q=srv")
	assert.Equal(t, url.Values{"kind": {"a", "b"}, "ret": {"q=srv"}}, list.PagerHidden)
}

// What a list reads from its address is bounded where it is read: the search
// and every value of a filter cut to MaxValueLength characters, every value
// of a filter kept; what fits is read as before.
func TestParseBoundsWhatItReads(t *testing.T) {
	t.Parallel()

	var seen url.Values

	spec := &Spec{
		Path: "/things", Cookie: "webui_things_list", Sorts: []string{"name"}, Sizes: []int{10, 25},
		ParseFilters: func(v url.Values) Filters {
			seen = v

			return &stubKinds{Kinds: v["kind"]}
		},
		FilterParams: []string{"kind"},
	}

	long := strings.Repeat("é", MaxValueLength+1)
	cut := strings.Repeat("é", MaxValueLength)

	kinds := make([]string, 50)
	for i := range kinds {
		kinds[i] = long
	}

	q := spec.Parse(url.Values{"q": {long}, "kind": kinds})
	assert.Equal(t, cut, q.Q, "the search is cut on a character")
	require.Len(t, seen["kind"], len(kinds), "a filter keeps every value")
	assert.Equal(t, cut, seen["kind"][0], "every value of a filter is cut")
	assert.Equal(t, long, kinds[0], "the address itself is left as it is")

	within := strings.Repeat("é", MaxValueLength-2)
	q = spec.Parse(url.Values{"q": {" " + within + " "}, "kind": {"a", cut}})
	assert.Equal(t, within, q.Q, "a search within the bound is read as before")
	assert.Equal(t, []string{"a", cut}, seen["kind"])
	assert.Equal(t, cut, Parse(url.Values{"q": {long}}, []string{"name"}, DefaultSizes).Q,
		"the lists of a sheet are bounded the same way")
}

// The state of a list is kept for the session only when its cookie fits what a
// browser accepts; a state too long forgets the one kept before, rather than
// leaving an older one to be restored.
func TestKeepStateFitsACookie(t *testing.T) {
	t.Parallel()

	spec := &Spec{
		Path: "/things", Cookie: "webui_things_list", Sorts: []string{"name"}, Sizes: []int{10, 25},
		ParseFilters: func(v url.Values) Filters { return &stubKinds{Kinds: v["kind"]} },
		FilterParams: []string{"kind"},
	}

	keep := func(v url.Values) *http.Cookie {
		rec := httptest.NewRecorder()
		spec.KeepState(rec, spec.Parse(v))

		for _, header := range rec.Header().Values("Set-Cookie") {
			assert.LessOrEqual(t, len(header), MaxCookieSize, "a browser refuses a bigger cookie")
		}

		cookies := rec.Result().Cookies()
		require.Len(t, cookies, 1)

		return cookies[0]
	}

	kinds := make([]string, 20)
	for i := range kinds {
		kinds[i] = strings.Repeat("é", MaxValueLength)
	}

	forgotten := keep(url.Values{"kind": kinds})
	assert.Empty(t, forgotten.Value, "a state too long is not kept")
	assert.Negative(t, forgotten.MaxAge, "and the state kept before is forgotten")

	kept := keep(url.Values{"q": {strings.Repeat("é", MaxValueLength)}})
	assert.NotEmpty(t, kept.Value, "the longest search is kept")
	assert.Zero(t, kept.MaxAge, "for the browser session")
}

// What a link carries of a list is bounded as a whole, as the link writes it:
// its state (?ret=) and its origin (?origin=), each at most MaxOriginLength
// bytes once escaped. A longer state still filters the page but is not
// carried, the way back restoring the state kept for the session; a longer
// origin is none.
func TestLinksCarryABoundedState(t *testing.T) {
	t.Parallel()

	spec := &Spec{
		Path: "/things", Cookie: "webui_things_list", Sorts: []string{"name"}, Sizes: []int{10, 25},
		ParseFilters: func(v url.Values) Filters { return &stubKinds{Kinds: v["kind"]} },
		FilterParams: []string{"kind"},
	}

	kinds := make([]string, 20)
	for i := range kinds {
		kinds[i] = strings.Repeat("\U0001F600", MaxValueLength)
	}

	q := spec.Parse(url.Values{"kind": kinds, PageParam: {"2"}})
	assert.Len(t, q.Values()["kind"], len(kinds), "the list still filters on every value")
	assert.Empty(t, q.Encode(q.Page), "a state too long is not carried")

	sheet := httptest.NewRequest(http.MethodGet, "/webui/things/1?ret="+url.QueryEscape(q.WithPage(2).Encode()), nil)
	assert.Empty(t, spec.Ret(sheet), "nor carried on by a sheet")

	q = spec.Parse(url.Values{"q": {"srv"}, "kind": {"a", "b"}, PageParam: {"2"}})
	assert.Equal(t, "kind=a&kind=b&page=2&q=srv", q.Encode(q.Page), "a state within the bound is carried as before")

	accented := "/" + strings.Repeat("é", 400)
	require.LessOrEqual(t, len(accented), common.MaxOriginLength, "short enough as it is")
	assert.Empty(t, spec.Parse(url.Values{OriginParam: {accented}}).Origin, "an origin too long once escaped is none")

	r := httptest.NewRequest(http.MethodGet, "/webui/things?"+strings.Repeat("x=&", 600), nil)
	assert.Empty(t, Origin(r), "nor the address of a page too long once escaped")

	r = httptest.NewRequest(http.MethodGet, "/webui/things/1?origin="+url.QueryEscape("/"+strings.Repeat("/", 300_000)), nil)
	assert.Empty(t, OriginThrough(r), "the tabs of a sheet carry a bounded origin only")

	r = httptest.NewRequest(http.MethodGet, "/webui/things/1?origin=%2Fwebui%2Fdashboard", nil)
	assert.Equal(t, "/webui/dashboard", OriginThrough(r), "an origin within the bound goes through as before")
}

// A state or an origin longer than the bound before escaping is dropped
// before it is read or escaped. Not parallel: it counts the allocations of
// the whole process.
func TestTooLongIsDroppedBeforeAnyWork(t *testing.T) {
	spec := &Spec{
		Path: "/things", Cookie: "webui_things_list", Sorts: []string{"name"}, Sizes: []int{10, 25},
		ParseFilters: func(v url.Values) Filters { return &stubKinds{Kinds: v["kind"]} },
		FilterParams: []string{"kind"},
	}

	short := httptest.NewRequest(http.MethodGet, "/webui/things/1?ret="+url.QueryEscape("kind=a&page=2"), nil)
	long := httptest.NewRequest(http.MethodGet,
		"/webui/things/1?ret="+url.QueryEscape(strings.Repeat("kind=x&", 9_000)), nil)

	var ret string

	assert.LessOrEqual(t,
		testing.AllocsPerRun(10, func() { ret = spec.Ret(long) }),
		testing.AllocsPerRun(10, func() { spec.Ret(short) }),
		"a state too long costs no more than a short one")
	assert.Empty(t, ret)

	origin := "/" + strings.Repeat("/", 300_000)
	kept := true

	assert.Zero(t, testing.AllocsPerRun(10, func() { kept = carriable(origin) }), "nor is it escaped")
	assert.False(t, kept)
}

func testSpec() *Spec {
	return &Spec{
		Path: "/things", Cookie: "webui_things_list", Sorts: []string{"name", "state"}, Sizes: []int{10, 25},
		ParseFilters: func(v url.Values) Filters {
			if kind := v.Get("kind"); kind == "a" || kind == "b" {
				return &stubFilters{Kind: kind}
			}

			return &stubFilters{}
		},
		FilterParams: []string{"kind"},
	}
}

func TestQuery(t *testing.T) {
	t.Parallel()

	spec := testSpec()

	q := spec.Parse(url.Values{
		"q": {" srv "}, "kind": {"b"}, "sort": {"state"}, "dir": {"desc"}, "page": {"3"}, "size": {"25"}, "bogus": {"1"},
	})
	assert.Equal(t, "srv", q.Q)
	assert.Equal(t, "state", q.Sort)
	assert.Equal(t, "desc", q.Dir)
	assert.Equal(t, 3, q.Page)
	assert.Equal(t, 25, q.Size)
	assert.Equal(t, 1, q.FiltersCount())
	assert.Equal(t, "dir=desc&kind=b&page=3&q=srv&size=25&sort=state", q.Encode(q.Page))
	assert.Equal(t, map[string]string{"sort": "state", "dir": "desc", "size": "25"}, q.ToolbarHidden())
	assert.Equal(t, url.Values{"q": {"srv"}, "kind": {"b"}, "sort": {"state"}, "dir": {"desc"}}, q.PagerHidden())
	assert.Equal(t, q.Encode(q.Page), spec.RetOf(q.Encode(q.Page)).Encode(3), "the carried state reads back")

	dflt := spec.Parse(url.Values{"sort": {"name"}, "dir": {"asc"}, "size": {"10"}, "page": {"1"}, "kind": {"zzz"}})
	assert.Empty(t, dflt.Encode(dflt.Page), "the default state is carried as nothing")
	assert.Equal(t, 0, dflt.FiltersCount())

	assert.Equal(t, "/webui/things", spec.ListURL(""))
	assert.Equal(t, "/webui/things?q=srv", spec.ListURL("q=srv&bogus=1&page=1"), "unknown parameters are dropped")
	assert.Equal(t, "/webui/things?reset=1", spec.ResetURL())
	assert.Equal(t, "/webui/things?reset=1", spec.ExplicitListURL(url.Values{}))
	assert.Equal(t, "/webui/things?kind=a", spec.ExplicitListURL(url.Values{"kind": {"a"}}))
	assert.Equal(t, "/webui/things/new?ret=q%3Dsrv", WithRet("/webui/things/new", "q=srv"))
	assert.Equal(t, "/webui/things/new", WithRet("/webui/things/new", ""))
	assert.Equal(t, "/webui/things/1?ret=page%3D2&x=1", WithQuery("/webui/things/1?ret=page%3D2", url.Values{"x": {"1"}}))

	assert.True(t, spec.HasParams(url.Values{"kind": {"a"}}))
	assert.True(t, spec.HasParams(url.Values{"reset": {"1"}}))
	assert.False(t, spec.HasParams(url.Values{"done": {"created"}}))

	b := q.Bounds(60)
	assert.Equal(t, Bounds{Page: 3, Pages: 3, From: 50, To: 60}, b)
	assert.Equal(t, Bounds{Page: 1, Pages: 1, From: 0, To: 4}, Parse(url.Values{"page": {"9"}}, spec.Sorts, spec.Sizes).Bounds(4),
		"the page is bounded by the count")

	pager := spec.Pager(q, "51 à 60 sur 60", b)
	assert.Equal(t, "/webui/things?dir=desc&kind=b&page=2&q=srv&size=25&sort=state", pager.PrevURL)
	assert.Empty(t, pager.NextURL)
}

func TestFirstDesc(t *testing.T) {
	t.Parallel()

	spec := &Spec{Path: "/things", Sorts: []string{"start", "name"}, Sizes: []int{10}, FirstDesc: true}

	dflt := spec.Parse(url.Values{})
	assert.Equal(t, "start", dflt.Sort)
	assert.Equal(t, DirDesc, dflt.Dir, "the first key sorts descending by default")
	assert.Empty(t, dflt.Encode(1), "the default state is carried as nothing")

	asc := spec.Parse(url.Values{"sort": {"start"}, "dir": {"asc"}})
	assert.Equal(t, DirAsc, asc.Dir)
	assert.Equal(t, "dir=asc&sort=start", asc.Encode(1), "the ascending order of the first key is said")

	name := spec.Parse(url.Values{"sort": {"name"}})
	assert.Equal(t, DirAsc, name.Dir, "the other keys start ascending")
	assert.Equal(t, "dir=asc&sort=name", name.Encode(1))
}

func TestDefaultSize(t *testing.T) {
	t.Parallel()

	spec := &Spec{Path: "/things", Sorts: []string{"id"}, Sizes: []int{10, 25, 50}, DefaultSize: 25}

	dflt := spec.Parse(url.Values{})
	assert.Equal(t, 25, dflt.Size, "the rows per page by default")
	assert.Empty(t, dflt.Encode(1), "the default state is carried as nothing")

	ten := spec.Parse(url.Values{"size": {"10"}})
	assert.Equal(t, 10, ten.Size)
	assert.Equal(t, "size=10", ten.Encode(1), "the first size is said when it is not the default")

	assert.Equal(t, 25, spec.Parse(url.Values{"size": {"7"}}).Size, "an unknown size falls back to the default")
}

func TestKeptState(t *testing.T) {
	t.Parallel()

	spec := testSpec()

	// A request that says something keeps its state, the page apart, and is
	// not redirected.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/webui/things?q=ab&kind=a&sort=state&dir=asc&size=25&page=2", nil)
	assert.False(t, spec.Restore(rec, req))
	require.Len(t, rec.Result().Cookies(), 1)
	cookie := rec.Result().Cookies()[0]
	assert.Equal(t, "webui_things_list", cookie.Name)
	assert.Equal(t, "/webui/things", cookie.Path)
	assert.True(t, cookie.HttpOnly)
	assert.Equal(t, "dir=asc&kind=a&q=ab&size=25&sort=state", unescape(t, cookie.Value), "the page apart")

	// A request that says nothing is sent to the kept state, on the first
	// page, with the result of the previous action.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/webui/things?done=created&name=x", nil)
	req.AddCookie(cookie)
	assert.True(t, spec.Restore(rec, req))
	assert.Equal(t, http.StatusSeeOther, rec.Code)
	assert.Equal(t, "/webui/things?dir=asc&done=created&kind=a&name=x&q=ab&size=25&sort=state",
		unescape(t, rec.Header().Get("Location")))

	// A fragment of the live list that changes a filter or the sort keeps
	// them, and is never redirected, even when it says nothing.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/webui/things?fragment=list&kind=b&sort=name&dir=desc", nil)
	req.AddCookie(cookie)
	assert.False(t, spec.Restore(rec, req))
	require.Len(t, rec.Result().Cookies(), 1)
	assert.Equal(t, "dir=desc&kind=b&sort=name", unescape(t, rec.Result().Cookies()[0].Value),
		"the search and the size went back to the default")

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/webui/things?fragment=list", nil)
	req.AddCookie(cookie)
	assert.False(t, spec.Restore(rec, req), "a fragment is rendered as asked")
	assert.Empty(t, rec.Result().Cookies())

	// A page alone: nothing to keep, the cookie is forgotten.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/webui/things?page=3", nil)
	req.AddCookie(cookie)
	assert.False(t, spec.Restore(rec, req))
	require.Len(t, rec.Result().Cookies(), 1)
	assert.Equal(t, -1, rec.Result().Cookies()[0].MaxAge)

	// The explicit reset forgets the kept state.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/webui/things?reset=1", nil)
	req.AddCookie(cookie)
	assert.False(t, spec.Restore(rec, req))
	require.Len(t, rec.Result().Cookies(), 1)
	assert.Equal(t, -1, rec.Result().Cookies()[0].MaxAge)

	// Without a cookie, nothing to restore.
	rec = httptest.NewRecorder()
	assert.False(t, spec.Restore(rec, httptest.NewRequest(http.MethodGet, "/webui/things", nil)))
}

func unescape(t *testing.T, s string) string {
	t.Helper()

	out, err := url.QueryUnescape(s)
	require.NoError(t, err)

	return out
}

func TestCounter(t *testing.T) {
	t.Parallel()

	translate := func(key string, args ...any) string {
		if len(args) == 0 {
			return key
		}

		return key + "/" + args[0].(string) //nolint:forcetypeassert // test stub
	}

	c := Counter{"one", "many", "shown_one", "shown_many"}
	assert.Equal(t, "one", c.Text(translate, 1, 1))
	assert.Equal(t, "many/total", c.Text(translate, 3, 3))
	assert.Equal(t, "shown_one/total", c.Text(translate, 3, 1))
	assert.Equal(t, "shown_many/total", c.Text(translate, 3, 2))
}
