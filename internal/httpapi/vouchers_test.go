package httpapi

import (
	"context"
	"errors"
	"math"
	"modles/internal/auth"
	"modles/internal/domain"
	"modles/internal/store"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestVoucherFlow(t *testing.T) {
	srv, st := testHTTPAPIEnv(t, nil)
	mux := http.NewServeMux()
	srv.Register(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()
	ctx := context.Background()
	acc := domain.Account{Name: "voucher", Slug: "voucher", Status: 1}
	if err := st.CreateAccount(ctx, &acc); err != nil {
		t.Fatal(err)
	}
	hash, err := auth.HashPassword("portal-test-password")
	if err != nil {
		t.Fatal(err)
	}
	if err = st.CreateUser(ctx, &domain.ConsoleUser{Username: "buyer", PasswordHash: hash, Role: domain.RoleAccount, AccountID: &acc.ID, Status: 1}); err != nil {
		t.Fatal(err)
	}
	admin := loginToken(t, ts.URL, "admin", "password12345")
	buyer := loginToken(t, ts.URL, "buyer", "portal-test-password")
	base := ts.URL + "/api/v1/"
	issue := map[string]any{"amount": "1.123456", "count": 4, "days": 1}
	if status, _ := apiDo(t, "POST", base+"vouchers", buyer, issue); status != 403 {
		t.Fatal(status)
	}
	if status, _ := apiDo(t, "POST", base+"vouchers", admin, map[string]any{"amount": "1.1234567", "count": 1}); status != 400 {
		t.Fatal(status)
	}
	status, data := apiDo(t, "POST", base+"vouchers", admin, issue)
	if status != 200 {
		t.Fatal(status)
	}
	codes := data["codes"].([]any)
	if len(codes) != 4 {
		t.Fatal(len(codes))
	}
	res := make(chan int, 32)
	for i := 0; i < 32; i++ {
		go func() {
			status, _ := apiDo(t, "POST", base+"redeem", buyer, map[string]any{"code": codes[0]})
			res <- status
		}()
	}
	wins, limited, used := 0, 0, 0
	for i := 0; i < 32; i++ {
		switch status := <-res; status {
		case 200:
			wins++
		case 409:
			used++
		case 429:
			limited++
		default:
			t.Fatal(status)
		}
	}
	if limited == 0 || used == 0 {
		t.Fatal(limited, used)
	}
	rows, n, err := st.ListAccountLedger(ctx, acc.ID, 1, 10)
	balance, e := st.GetAccountBalance(ctx, acc.ID)
	if err != nil || e != nil || wins != 1 || n != 1 || rows[0].DeltaMicro != 1123456 || balance != 1123456 {
		t.Fatal(wins, n, balance, err, e)
	}
	list, err := st.Vouchers(ctx, 1)
	if err != nil || len(list) != 4 || list[3].LedgerID == nil || *list[3].LedgerID != rows[0].ID {
		t.Fatal(err)
	}
	if err = st.VoidVoucher(ctx, list[2].ID); err != nil {
		t.Fatal(err)
	}
	if _, err = st.DB().Exec("UPDATE vouchers SET expires_at=NOW() WHERE id=?", list[1].ID); err != nil {
		t.Fatal(err)
	}
	for _, i := range []int{1, 2} {
		if _, err = st.RedeemVoucher(ctx, codes[i].(string), acc.ID, "buyer"); !errors.Is(err, store.ErrVoucherUnavailable) {
			t.Fatal(i, err)
		}
	}
	if _, _, err = st.TopUpAccount(ctx, acc.ID, math.MaxInt64-balance, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = st.RedeemVoucher(ctx, codes[3].(string), acc.ID, "buyer"); err == nil {
		t.Fatal("overflow")
	}
	if _, _, err = st.TopUpAccount(ctx, acc.ID, -2000000, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = st.RedeemVoucher(ctx, codes[3].(string), acc.ID, "buyer"); err != nil {
		t.Fatal("rollback", err)
	}
}
