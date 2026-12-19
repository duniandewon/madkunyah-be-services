package server

import (
	"context"
	"net/http"
	"time"

	"github.com/duniandewon/madkunyah-be-service/internal/auth"
	"github.com/duniandewon/madkunyah-be-service/internal/catalog"
	"github.com/duniandewon/madkunyah-be-service/internal/config"
	"github.com/duniandewon/madkunyah-be-service/internal/domain"
	"github.com/duniandewon/madkunyah-be-service/internal/httpx"
	"github.com/duniandewon/madkunyah-be-service/internal/order"
	"github.com/duniandewon/madkunyah-be-service/internal/outlet"
	"github.com/duniandewon/madkunyah-be-service/internal/pos"
	"github.com/duniandewon/madkunyah-be-service/internal/shift"
	"github.com/duniandewon/madkunyah-be-service/internal/staff"
	"github.com/duniandewon/madkunyah-be-service/platform/postgres"
	"github.com/go-chi/chi/v5"

	mw "github.com/duniandewon/madkunyah-be-service/internal/middleware"
	credis "github.com/duniandewon/madkunyah-be-service/platform/redis"
	chimw "github.com/go-chi/chi/v5/middleware"
)

type Deps struct {
	Config  *config.Config
	DB      *postgres.DB
	Redis   *credis.Client
	Auth    *auth.Handler
	Tokens  mw.TokenVerifier
	Access  mw.AccessResolver
	Devices mw.DeviceChecker
	Staff   *staff.Handler
	POS     *pos.Handler
	Catalog *catalog.Handler
	Shifts  *shift.Handler
	Orders  *order.Handler
	Outlets *outlet.Handler
}

const (
	readHeaderTimeout = 5 * time.Second
	idleTimeout       = 60 * time.Second
	maxHeaderBytes    = 16 << 10
	requestTimeout    = 25 * time.Second
	readyCheckTimeout = 3 * time.Second
)

func New(d Deps) *http.Server {
	return &http.Server{
		Addr:              ":" + d.Config.HTTP.Port,
		Handler:           Router(d),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       d.Config.HTTP.ReadTimeout,
		WriteTimeout:      d.Config.HTTP.WriteTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
}

func Router(d Deps) http.Handler {
	r := chi.NewRouter()

	r.Use(mw.RequestID)
	r.Use(mw.ClientIP(d.Config.HTTP.TrustedProxies))
	r.Use(mw.Logging)
	r.Use(mw.CORS(d.Config.HTTP.CORSOrigins))
	r.Use(mw.Recover)
	r.Use(mw.Timeout(requestTimeout))

	r.Get("/health", healthHandler())
	r.Get("/ready", readyHandler(d))
	r.Get("/.well-known/jwks.json", d.Auth.JWKS)

	authn := func(auds ...domain.Audience) func(http.Handler) http.Handler {
		return mw.Authenticate(d.Tokens, d.Redis, auds...)
	}

	r.Route("/v1", func(r chi.Router) {
		r.Route("/auth", func(r chi.Router) {
			r.Post("/otp/request", d.Auth.RequestOTP)
			r.Post("/otp/verify", d.Auth.VerifyOTP)
			r.Post("/token/refresh", d.Auth.Refresh)
			r.Post("/logout", d.Auth.Logout)
			// Self-service: acts only on the caller's own sessions, so it is
			// the one route shared by both browser audiences.
			r.With(authn(domain.AudienceCustomer, domain.AudienceStaff)).
				Post("/sessions/revoke-all", d.Auth.RevokeAll)
			// Unauthenticated: the device_enroll code in the body is the
			// credential.
			r.Post("/devices/enroll", d.Auth.EnrollDevice)
			r.With(authn(domain.AudienceStaff), mw.LoadStaffAccess(d.Access)).
				Post("/devices/{deviceID}/revoke", d.Auth.RevokeDevice)
		})

		r.Group(func(r chi.Router) {
			r.Use(authn(domain.AudienceCustomer))
			r.Get("/me", d.Auth.Me)
			r.Post("/me/identifiers/otp", d.Auth.RequestIdentifierOTP)
			r.Post("/me/identifiers", d.Auth.AddIdentifier)
		})

		r.Route("/staff", func(r chi.Router) {
			r.Use(authn(domain.AudienceStaff), mw.LoadStaffAccess(d.Access))
			r.Get("/me", d.Auth.Me)
			r.Get("/me/outlets", d.Outlets.Mine)
			r.Get("/me/access", d.Staff.MyAccess)
			r.Post("/me/pin", d.Staff.SetPIN)
			r.Delete("/{staffID}/pin", d.Staff.ResetPIN)
			r.Put("/{staffID}/global-roles/{role}", d.Staff.GrantGlobalRole)
			r.Delete("/{staffID}/global-roles/{role}", d.Staff.RevokeGlobalRole)
			r.Post("/{staffID}/deactivate", d.Staff.Deactivate)
			r.Post("/{staffID}/sessions/revoke-all", d.Staff.RevokeSessions)
		})

		r.Route("/outlets/{outletID}/staff", func(r chi.Router) {
			r.Use(authn(domain.AudienceStaff), mw.LoadStaffAccess(d.Access),
				mw.RequireOutletPermission(domain.PermStaffManage))
			r.Get("/", d.Staff.List)
			r.Post("/", d.Staff.Create)
			r.Put("/{staffID}/roles/{role}", d.Staff.GrantRole)
			r.Delete("/{staffID}/roles/{role}", d.Staff.RevokeRole)
		})

		r.Group(func(r chi.Router) {
			r.Use(authn(domain.AudienceStaff), mw.LoadStaffAccess(d.Access), mw.MaxBodyBytes(catalogBodyLimit))
			catalogRoutes(r, d.Catalog)
			outletCatalogRoutes(r, d.Catalog)
		})

		// Dashboard shift views are read-only: shifts are opened and closed
		// on the POS alone (FR-SH-8).
		r.Group(func(r chi.Router) {
			r.Use(authn(domain.AudienceStaff), mw.LoadStaffAccess(d.Access), mw.RequireOutletRole)
			r.Get("/outlets/{outletID}/shifts", d.Shifts.List)
			r.Get("/outlets/{outletID}/shifts/{shiftID}", d.Shifts.Get)
			r.Get("/outlets/{outletID}/orders", d.Orders.List)
			r.Get("/outlets/{outletID}/orders/{orderID}", d.Orders.Get)
		})

		r.Group(func(r chi.Router) {
			r.Use(authn(domain.AudienceStaff), mw.LoadStaffAccess(d.Access), mw.MaxBodyBytes(outletBodyLimit))
			outletRoutes(r, d.Outlets)
		})

		// Public: the online shop browses without signing in.
		r.Group(func(r chi.Router) {
			r.Use(mw.RateLimitIP(d.Redis, "catalog_public", d.Config.Catalog.PublicRateLimit, time.Minute))
			r.Get("/outlets", d.Catalog.PublicOutlets)
			r.With(compress).Get("/outlets/{outletID}/menu", d.Catalog.Menu)
		})

		r.Route("/pos", func(r chi.Router) {
			r.Use(authn(domain.AudiencePOS), mw.RequireActiveDevice(d.Devices))
			r.Get("/roster", d.POS.Roster)
			r.Post("/pin-failures", d.POS.PINFailures)
			r.With(compress).Get("/catalog", d.Catalog.Bundle)
			r.With(mw.MaxBodyBytes(catalogBodyLimit), mw.RequireActingStaff(d.Access)).
				Put("/sold-out", d.Catalog.POSSetSoldOut)
			r.Group(func(r chi.Router) {
				r.Use(mw.MaxBodyBytes(shiftBodyLimit), mw.RequireActingStaff(d.Access))
				r.Get("/shifts/current", d.Shifts.POSCurrent)
				r.Post("/shifts", d.Shifts.POSOpen)
				r.Post("/shifts/{shiftID}/close", d.Shifts.POSClose)
			})
			r.Group(func(r chi.Router) {
				r.Use(mw.RequireActingStaff(d.Access))
				posOrderRoutes(r, d.Orders)
			})
		})
	})

	return r
}

// catalogBodyLimit caps catalog request bodies (NFR-SEC-2).
const catalogBodyLimit = 64 << 10

// shiftBodyLimit caps shift request bodies, which carry two IDs at most.
const shiftBodyLimit = 4 << 10

// orderBodyLimit caps placement and add-lines bodies, which carry up to
// 100 lines; the other order bodies take shiftBodyLimit (NFR-SEC-3).
const orderBodyLimit = 64 << 10

// posOrderRoutes mounts the POS order routes. Permissions are checked per
// action in the service; reads need only a role at the outlet, which
// RequireActingStaff already enforces.
func posOrderRoutes(r chi.Router, h *order.Handler) {
	lines := r.With(mw.MaxBodyBytes(orderBodyLimit))
	small := r.With(mw.MaxBodyBytes(shiftBodyLimit))
	r.Get("/orders", h.POSList)
	r.Get("/orders/{orderID}", h.POSGet)
	lines.Post("/orders", h.POSPlace)
	lines.Post("/orders/{orderID}/lines", h.POSAddLines)
	small.Post("/orders/{orderID}/lines/{lineID}/void", h.POSVoidLine)
	small.Post("/orders/{orderID}/cancel", h.POSCancel)
	small.Post("/orders/{orderID}/payments", h.POSPay)
	// POS controls (pos-controls FR-OPN-1); step-up is checked in the
	// service.
	small.Put("/orders/{orderID}/discount", h.POSSetOrderDiscount)
	small.Delete("/orders/{orderID}/discount", h.POSRemoveOrderDiscount)
	small.Put("/orders/{orderID}/lines/{lineID}/discount", h.POSSetLineDiscount)
	small.Delete("/orders/{orderID}/lines/{lineID}/discount", h.POSRemoveLineDiscount)
	small.Put("/orders/{orderID}/lines/{lineID}/price", h.POSSetPrice)
	small.Delete("/orders/{orderID}/lines/{lineID}/price", h.POSRemovePrice)
}

// outletBodyLimit caps outlet bodies, which carry six short fields
// (outlet-crud-spec §3.7).
const outletBodyLimit = 4 << 10

// outletRoutes mounts outlet management. Writes need outlet.manage through
// a global role; on an outlet the caller cannot reach they get 404 first.
// The public GET /v1/outlets stays separate (FR-OTL-6).
func outletRoutes(r chi.Router, h *outlet.Handler) {
	manage := mw.RequireGlobalPermission(domain.PermOutletManage)
	one := r.With(mw.RequireOutletRole)
	r.With(manage).Post("/outlets", h.Create)
	one.Get("/outlets/{outletID}", h.Get)
	one.With(manage).Patch("/outlets/{outletID}", h.Update)
	one.With(manage).Post("/outlets/{outletID}/deactivate", h.Deactivate)
	one.With(manage).Post("/outlets/{outletID}/activate", h.Activate)
}

// compress gzips the menu and the POS bundle, the two large catalog
// responses (NFR-PERF-2).
var compress = chimw.Compress(5, "application/json")

// catalogRoutes mounts the dashboard catalog. Any role, outlet or global,
// may read it; writes need catalog.manage through a global role. There is
// no DELETE: catalog entities are archived, never removed.
func catalogRoutes(r chi.Router, h *catalog.Handler) {
	read := r.With(mw.RequireAnyRole)
	write := r.With(mw.RequireGlobalPermission(domain.PermCatalogManage))

	read.Get("/categories", h.ListCategories)
	read.Get("/categories/{categoryID}", h.GetCategory)
	write.Post("/categories", h.CreateCategory)
	write.Patch("/categories/{categoryID}", h.UpdateCategory)

	read.Get("/products", h.ListProducts)
	read.Get("/products/{productID}", h.GetProduct)
	write.Post("/products", h.CreateProduct)
	write.Patch("/products/{productID}", h.UpdateProduct)
	write.Post("/products/{productID}/variants", h.CreateVariant)
	write.Patch("/products/{productID}/variants/{variantID}", h.UpdateVariant)
	write.Put("/products/{productID}/modifier-groups", h.SetProductGroups)

	read.Get("/modifier-groups", h.ListGroups)
	read.Get("/modifier-groups/{groupID}", h.GetGroup)
	write.Post("/modifier-groups", h.CreateGroup)
	write.Patch("/modifier-groups/{groupID}", h.UpdateGroup)
	write.Post("/modifier-groups/{groupID}/modifiers", h.CreateModifier)
	write.Patch("/modifier-groups/{groupID}/modifiers/{modifierID}", h.UpdateModifier)
}

// outletCatalogRoutes mounts the per-outlet catalog. Every route needs a
// role reaching the outlet (404 otherwise); settings writes check each
// field's permission in the service (FR-OUT-4).
func outletCatalogRoutes(r chi.Router, h *catalog.Handler) {
	r = r.With(mw.RequireOutletRole)
	r.Get("/outlets/{outletID}/catalog", h.OutletCatalog)
	r.Put("/outlets/{outletID}/products/{productID}/channels/{channel}", h.SetChannelSettings)
	r.Delete("/outlets/{outletID}/products/{productID}/channels/{channel}", h.ResetChannelSettings)
	r.Get("/outlets/{outletID}/sold-out", h.ListSoldOut)
	r.With(mw.RequireOutletPermission(domain.PermSoldOutToggle)).Put("/outlets/{outletID}/sold-out", h.SetSoldOut)
}

func healthHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func readyHandler(d Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), readyCheckTimeout)
		defer cancel()

		checks := map[string]string{"database": "ok", "redis": "ok"}
		status := http.StatusOK

		if err := d.DB.Health(ctx); err != nil {
			checks["database"] = "unavailable"
			status = http.StatusServiceUnavailable
		}

		if err := d.Redis.Health(ctx); err != nil {
			checks["redis"] = "unavailable"
			status = http.StatusServiceUnavailable
		}

		httpx.JSON(w, status, checks)
	}
}
