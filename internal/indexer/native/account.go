package native

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"

	"cinearr/internal/dom"
	"cinearr/internal/i18n"
)

// account is how a site is read by a signed-in member, with the cookies of a
// session kept between the requests: it is opened the first time, then once
// it has expired (HttpIndexerBase.FetchIndexerResponse).
type account struct {
	// signedIn tells a page made for a member (the contrary of
	// CheckIfLoginNeeded).
	signedIn func(ix *Indexer, resp *http.Response, body []byte) bool
	// login opens a session, ix keeping the cookies it receives (DoLogin).
	login func(ctx context.Context, ix *Indexer) error
}

// asMember sends a request with the session, logging in when the site asks
// for it. request receives the indexer that has the cookies.
func (ix *Indexer) asMember(ctx context.Context, a account, request func(*Indexer) (*http.Response, []byte, error)) (*http.Response, []byte, error) {
	ix.mu.Lock()
	member := ix.member
	ix.mu.Unlock()
	for try := 0; ; try++ {
		if member == nil || try > 0 {
			var err error
			if member, err = ix.signIn(ctx, a, member); err != nil {
				return nil, nil, err
			}
		}
		resp, body, err := request(member)
		if err != nil {
			return nil, nil, err
		}
		switch {
		case resp.StatusCode == http.StatusTooManyRequests:
			return nil, nil, i18n.Errorf("%s: too many requests, try again later", ix.Name)
		case resp.StatusCode >= http.StatusBadRequest:
			return nil, nil, i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
		case resp.StatusCode == http.StatusOK && len(body) > 0 && body[0] == 'd': // a .torrent
			return resp, body, nil
		case a.signedIn(member, resp, body):
			return resp, body, nil
		case try > 0:
			return nil, nil, i18n.Errorf("%s: redirected to the login page (session expired or invalid credentials)", ix.Name)
		}
	}
}

// signIn opens a session. expired is the one the site refused: when another
// search has replaced it meanwhile, the new one is returned without logging
// in again.
func (ix *Indexer) signIn(ctx context.Context, a account, expired *Indexer) (*Indexer, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.member != expired {
		return ix.member, nil
	}
	client := *ix.client
	client.Jar, _ = cookiejar.New(nil)
	member := &Indexer{ID: ix.ID, Name: ix.Name, BaseURL: ix.BaseURL, Def: ix.Def, Settings: ix.Settings, client: &client}
	if err := a.login(ctx, member); err != nil {
		return nil, err
	}
	ix.member = member
	return member, nil
}

// cookie is the value of a cookie of the session, "" when it is not there.
func (ix *Indexer) cookie(name string) string {
	if u, err := url.Parse(ix.base()); err == nil && ix.client.Jar != nil {
		for _, c := range ix.client.Jar.Cookies(u) {
			if c.Name == name {
				return c.Value
			}
		}
	}
	return ""
}

// loginRefused is the error of a login the site did not accept: its message,
// for a wrong password or a captcha, when the page has one.
func (ix *Indexer) loginRefused(resp *http.Response, message string) error {
	if message = strings.Join(strings.Fields(message), " "); message != "" {
		return i18n.Errorf("%s: login refused: %s", ix.Name, message)
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return i18n.Errorf("%s: HTTP answer %d", ix.Name, resp.StatusCode)
	}
	return i18n.Errorf("%s: redirected to the login page (session expired or invalid credentials)", ix.Name)
}

// find gives the text of the first element of a selector, "" without any.
func find(n *dom.Node, selector string) string {
	if e, _ := dom.QuerySelector(n, selector); e != nil {
		return strings.TrimSpace(dom.Text(e))
	}
	return ""
}

// findAttr gives an attribute of the first element of a selector.
func findAttr(n *dom.Node, selector, name string) string {
	if e, _ := dom.QuerySelector(n, selector); e != nil {
		v, _ := dom.Attr(e, name)
		return strings.TrimSpace(v)
	}
	return ""
}

// aboutVideo reports whether a release is a film or an episode by its
// categories; one without any may be.
func aboutVideo(categories []int) bool {
	for _, c := range categories {
		if c/1000 == catMovies/1000 || c/1000 == catTV/1000 {
			return true
		}
	}
	return len(categories) == 0
}
