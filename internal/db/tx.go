package db

import (
	"context"

	"github.com/devuo/opendx/internal/ent"
)

// Client returns the transaction's client when the operation is already in a
// transaction, or the given client otherwise.
func Client(ctx context.Context, client *ent.Client) *ent.Client {
	if tx := ent.TxFromContext(ctx); tx != nil {
		return tx.Client()
	}
	return client
}

// InTx runs work in the existing transaction or starts and commits a new one.
func InTx(ctx context.Context, client *ent.Client, work func(context.Context, *ent.Tx) error) error {
	if tx := ent.TxFromContext(ctx); tx != nil {
		return work(ctx, tx)
	}
	tx, err := client.Tx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := work(ent.NewTxContext(ctx, tx), tx); err != nil {
		return err
	}
	return tx.Commit()
}
