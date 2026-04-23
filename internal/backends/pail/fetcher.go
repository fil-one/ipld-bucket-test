package pail

import (
	"context"

	"github.com/ipfs/go-cid"
	ipld "github.com/ipld/go-ipld-prime"
	cidlink "github.com/ipld/go-ipld-prime/linking/cid"
	pailblock "github.com/storacha/go-pail/block"

	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

// fetcher adapts our blockstore.Blockstore onto go-pail's block.Fetcher
// interface. Every pail operation that needs to resolve a shard reaches here
// and reads the block from the caller-supplied blockstore.
type fetcher struct {
	bs blockstore.Blockstore
}

func newFetcher(bs blockstore.Blockstore) *fetcher { return &fetcher{bs: bs} }

func (f *fetcher) Get(ctx context.Context, link ipld.Link) (pailblock.Block, error) {
	c := linkToCID(link)
	data, err := f.bs.Get(ctx, c)
	if err != nil {
		return nil, err
	}
	return pailblock.New(link, data), nil
}

func cidToLink(c cid.Cid) ipld.Link { return cidlink.Link{Cid: c} }

func linkToCID(l ipld.Link) cid.Cid {
	if cl, ok := l.(cidlink.Link); ok {
		return cl.Cid
	}
	// Fallback: parse the link's string form. go-pail produces cidlink.Link
	// in practice, but defensive parsing avoids panic on exotic link types.
	c, err := cid.Parse(l.String())
	if err != nil {
		return cid.Undef
	}
	return c
}
