package ark

import "net/http"

// contentLinkAnswer is one entry of POST /content-links' reply (R3928): the
// entry's /content link, whether the file is indexed, and why it failed.
type contentLinkAnswer struct {
	URL     string `json:"url"`
	Indexed bool   `json:"indexed"`
	Path    string `json:"path"` // R3941: for POST /file/open
	Error   string `json:"error,omitempty"`
}

// contentLinksOp converts a batch of refs to /content links by the one rule
// (ContentURL, R3925), answering each in order; a failed entry fails alone.
// CRC: crc-Server.md | R3928, R3941
type contentLinksOp struct {
	srv       *Server
	refs      []string
	decodeErr error
}

func (o *contentLinksOp) init(srv *Server, r *http.Request) {
	o.srv = srv
	o.decodeErr = decodeBody(r, &o.refs)
}

// run maps every ref, then asks the DB actor once for the whole batch's
// indexed flags rather than once per entry.
// CRC: crc-Server.md | R3928
func (o *contentLinksOp) run() (any, error) {
	if o.decodeErr != nil {
		return nil, o.decodeErr
	}
	answers := make([]contentLinkAnswer, len(o.refs))
	paths := make([]string, len(o.refs))
	for i, ref := range o.refs {
		path, _, err := fileRefPath(ref)
		if err != nil {
			answers[i].Error = err.Error()
			continue
		}
		answers[i].URL, _ = ContentURL(ref) // cannot fail once fileRefPath has passed
		answers[i].Path = path              // R3941
		paths[i] = path
	}
	indexed, err := Sync(o.srv.db, func(db *DB) ([]bool, error) {
		flags := make([]bool, len(paths))
		for i, p := range paths {
			flags[i] = p != "" && db.IsIndexed(p)
		}
		return flags, nil
	})
	if err != nil {
		return nil, err
	}
	for i := range answers {
		answers[i].Indexed = indexed[i]
	}
	return answers, nil
}
