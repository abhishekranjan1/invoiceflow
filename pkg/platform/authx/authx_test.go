package authx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

func req(h map[string]string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/v1/invoices", nil)
	for k, v := range h {
		r.Header.Set(k, v)
	}
	return r
}

var full = map[string]string{"X-Principal-User": "usr_1", "X-Principal-Tenant": "ten_1", "X-Principal-Roles": "finance, viewer"}

func TestTrustedHeaderAuthenticator(t *testing.T) {
	p, ok := TrustedHeaderAuthenticator{Enabled: true}.Authenticate(req(full))
	if !ok || p.UserID != "usr_1" || p.TenantID != "ten_1" || len(p.Roles) != 2 || !p.HasRole(RoleFinance) || !p.HasRole(RoleViewer) || p.HasRole(RoleAdmin) {
		t.Fatalf("%+v ok=%v", p, ok)
	}
}

func TestTrustedHeaderDisabledIsUnauthenticated(t *testing.T) {
	if _, ok := (TrustedHeaderAuthenticator{}).Authenticate(req(full)); ok {
		t.Fatal("disabled authenticator must trust nothing")
	}
}

func TestTrustedHeaderNeedsUserAndTenant(t *testing.T) {
	for _, drop := range []string{"X-Principal-User", "X-Principal-Tenant"} {
		h := map[string]string{}
		for k, v := range full {
			if k != drop {
				h[k] = v
			}
		}
		if _, ok := (TrustedHeaderAuthenticator{Enabled: true}).Authenticate(req(h)); ok {
			t.Fatalf("missing %s must fail", drop)
		}
	}
}

func TestTrustedHeaderRolesAreCaseAndSpaceTolerant(t *testing.T) {
	h := map[string]string{"X-Principal-User": "u", "X-Principal-Tenant": "t", "X-Principal-Roles": " Admin ,, "}
	p, _ := TrustedHeaderAuthenticator{Enabled: true}.Authenticate(req(h))
	if len(p.Roles) != 1 || p.Roles[0] != RoleAdmin {
		t.Fatalf("%v", p.Roles)
	}
}

func serve(a Authenticator, roles []string, r *http.Request) (*httptest.ResponseRecorder, *Principal, string, string) {
	var got *Principal
	var tenant, user string
	h := Authenticate(a)(Require(roles...)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := FromContext(r.Context()); ok {
			got = &p
		}
		tenant, user = reqctx.TenantID(r.Context()), reqctx.UserID(r.Context())
		w.WriteHeader(http.StatusOK)
	})))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w, got, tenant, user
}

func TestMiddlewareStoresPrincipalAndReqctx(t *testing.T) {
	w, p, tenant, user := serve(TrustedHeaderAuthenticator{Enabled: true}, nil, req(full))
	if w.Code != 200 || p == nil || p.UserID != "usr_1" || tenant != "ten_1" || user != "usr_1" {
		t.Fatalf("code=%d p=%v tenant=%q user=%q", w.Code, p, tenant, user)
	}
}

func TestRequireUnauthenticated401(t *testing.T) {
	w, _, _, _ := serve(TrustedHeaderAuthenticator{}, []string{RoleViewer}, req(full))
	if w.Code != 401 || !strings.Contains(w.Body.String(), `"code":"auth.unauthenticated"`) || w.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("%d %s %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}
}

func TestRequireWithoutRolesStillNeedsLogin(t *testing.T) {
	w, _, _, _ := serve(TrustedHeaderAuthenticator{}, nil, req(full))
	if w.Code != 401 {
		t.Fatalf("%d", w.Code)
	}
}

func TestRequireForbidden403(t *testing.T) {
	w, _, _, _ := serve(TrustedHeaderAuthenticator{Enabled: true}, []string{RoleAdmin}, req(full))
	if w.Code != 403 || !strings.Contains(w.Body.String(), `"code":"auth.forbidden"`) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestRequireAnyRoleMatches(t *testing.T) {
	w, _, _, _ := serve(TrustedHeaderAuthenticator{Enabled: true}, []string{RoleAdmin, RoleFinance}, req(full))
	if w.Code != 200 {
		t.Fatalf("%d", w.Code)
	}
}

func TestProblemCarriesRequestID(t *testing.T) {
	r := req(nil)
	r = r.WithContext(reqctx.WithRequestID(r.Context(), "req_abc"))
	w, _, _, _ := serve(TrustedHeaderAuthenticator{Enabled: true}, []string{RoleViewer}, r)
	if !strings.Contains(w.Body.String(), `"request_id":"req_abc"`) {
		t.Fatal(w.Body)
	}
}

func TestFromContextEmpty(t *testing.T) {
	if _, ok := FromContext(req(nil).Context()); ok {
		t.Fatal("no principal expected")
	}
}
