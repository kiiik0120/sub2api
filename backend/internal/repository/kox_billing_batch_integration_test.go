//go:build integration

package repository

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/koxbilling"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestKOXBatchUsageCorrelationAndDedup(t *testing.T) {
	client := testEntClient(t)
	f := newBatchBillingFixture(t, client, 10)
	ctx := context.WithValue(t.Context(), ctxkey.ClientRequestID, uuid.NewString())
	account, key := uuid.NewString(), uuid.NewString()
	_, err := integrationDB.ExecContext(ctx, `INSERT INTO kox_service_accounts(account_id,kox_company_id) VALUES($1,$2)`, account, uuid.NewString())
	require.NoError(t, err)
	_, err = integrationDB.ExecContext(ctx, `INSERT INTO kox_api_keys(api_key_id,account_id,kox_user_id,key_digest,key_fingerprint,gateway_api_key_id) VALUES ($1,$2,'test',$3,'fixture',$4)`, key, account, uuid.NewString(), f.keyA)
	require.NoError(t, err)
	repo := NewUsageBillingRepositoryWithDependencies(client, integrationDB, NewUsageLogRepository(client, integrationDB), koxbilling.New(integrationDB))
	cmds := f.commands(uuid.NewString(), []batchBillingStep{{balance: 1}, {balance: 2}})
	for _, cmd := range cmds {
		cmd.Model = "fixture"
		cmd.KOXClientRequestID = uuid.NewString()
		cmd.LocalUsageLog = &service.UsageLog{UserID: cmd.UserID, APIKeyID: cmd.APIKeyID, AccountID: cmd.AccountID, RequestID: cmd.RequestID, Model: cmd.Model}
	}
	for attempt := range 2 {
		results, err := repo.ApplyBatch(ctx, cmds)
		require.NoError(t, err)
		require.Len(t, results, 2)
		for i, cmd := range cmds {
			require.Equal(t, attempt == 0, results[i].Result.Applied)
			var count int
			err = integrationDB.QueryRowContext(ctx, `SELECT count(*) FROM usage_logs l JOIN kox_usage_logs k ON k.provider_request_id=l.request_id
                JOIN kox_billing_outbox o ON o.usage_log_id=k.usage_log_id
                WHERE l.request_id=$1 AND k.request_id=$2 AND k.reservation_id=$3 AND k.revision=1 AND k.actual_cost=$4`,
				cmd.RequestID, cmd.KOXClientRequestID, "accounting:"+cmd.KOXClientRequestID, cmd.BalanceCost).Scan(&count)
			require.NoError(t, err)
			require.Equal(t, 1, count)
		}
	}
	var balance float64
	require.NoError(t, integrationDB.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=$1", f.userID).Scan(&balance))
	require.Equal(t, 7.0, balance)
}
