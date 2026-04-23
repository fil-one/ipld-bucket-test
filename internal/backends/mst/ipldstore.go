package mst

import (
	"context"

	blockformat "github.com/ipfs/go-block-format"
	"github.com/ipfs/go-cid"
	cbor "github.com/ipfs/go-ipld-cbor"

	"github.com/storacha/ipld-bucket-test/internal/blockstore"
)

// blockstoreShim adapts our blockstore.Blockstore onto go-ipld-cbor's
// IpldBlockstore interface so cbor.NewCborStore can hand back a
// cbor.IpldStore that the indigo MST package consumes. All MST node-block
// reads and writes flow through this shim, which means the harness's
// latency-wrapped and cached blockstores reach the MST unchanged.
type blockstoreShim struct {
	bs blockstore.Blockstore
}

func (s *blockstoreShim) Get(ctx context.Context, c cid.Cid) (blockformat.Block, error) {
	data, err := s.bs.Get(ctx, c)
	if err != nil {
		return nil, err
	}
	return blockformat.NewBlockWithCid(data, c)
}

func (s *blockstoreShim) Put(ctx context.Context, b blockformat.Block) error {
	return s.bs.Put(ctx, b.Cid(), b.RawData())
}

func newIpldStore(bs blockstore.Blockstore) cbor.IpldStore {
	return cbor.NewCborStore(&blockstoreShim{bs: bs})
}
