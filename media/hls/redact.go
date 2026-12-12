package hls

import (
	"errors"
	"net/url"
	"strings"
)

// redactURI returns uri without its userinfo, query and fragment, which can
// hold access tokens, for use in error text. It keeps the scheme, host and
// path.
func redactURI(uri string) string {
	if i := strings.IndexAny(uri, "?#"); i >= 0 {
		uri = uri[:i]
	}
	if scheme, rest, ok := strings.Cut(uri, "://"); ok {
		authority, path, _ := strings.Cut(rest, "/")
		if at := strings.LastIndexByte(authority, '@'); at >= 0 {
			authority = authority[at+1:]
		}
		uri = scheme + "://" + authority
		if path != "" || strings.Contains(rest, "/") {
			uri += "/" + path
		}
	}
	return uri
}

// uriError describes a URI that url.Parse refused without repeating the URI,
// since a url.Error holds it in full.
func uriError(err error) string {
	if ue, ok := errors.AsType[*url.Error](err); ok {
		return ue.Err.Error()
	}
	return "invalid URI"
}

// redactedError carries an error from Fetch with the URIs in its text
// redacted. Unwrap returns the original error.
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

// redactFetch wraps an error from fetching uri, prefixed with what, and
// removes uri's userinfo, query and fragment from its text.
func redactFetch(what, uri string, err error) error {
	msg := strings.ReplaceAll(what+": "+err.Error(), uri, redactURI(uri))
	return &redactedError{msg: msg, err: err}
}
