package config

import "testing"

// defaultConfig builds a Config whose PublicEndpoints are the in-code defaults
// (no PUBLIC_ENDPOINT_* env is set in the test environment).
func defaultConfig() *Config {
	return &Config{PublicEndpoints: discoverPublicEndpoints()}
}

func TestGuestBrowseEndpointsArePublic(t *testing.T) {
	c := defaultConfig()
	for _, p := range []string{
		"/booking.v1.BookingService/ListServiceCategories",
		"/booking.v1.BookingService/ListServicesInCategory",
		"/booking.v1.BookingService/ListCatalogItems",
		"/booking.v1.BookingService/ListProsForService",
		"/booking.v1.BookingService/GetProStorefront",
		"/booking.v1.BookingService/ListHomeBanners",
		"/booking.v1.BookingService/ListTopPros",
		"/user.v1.UserService/CheckServiceability",
		"/user.v1.UserService/ListServedAreas",
		// Guest Takes preview + its anonymous media token.
		"/feed.v1.FeedService/GetWatchProsFeed",
		"/user.v1.UserService/IssueGuestMediaToken",
		// Guest funnel telemetry (anonymous, device-keyed).
		"/interaction.v1.InteractionService/TrackFunnelEvent",
	} {
		if !c.IsPublicEndpoint(p) {
			t.Errorf("guest browse endpoint should be public: %s", p)
		}
	}
}

// TestLinkGuestDeviceStaysPrivate guards the device->account stitch: it must
// require auth so the gateway forwards the user identity that the stitch needs.
func TestLinkGuestDeviceStaysPrivate(t *testing.T) {
	c := defaultConfig()
	if c.IsPublicEndpoint("/interaction.v1.InteractionService/LinkGuestDevice") {
		t.Error("LinkGuestDevice must NOT be public — it needs the authed user identity")
	}
}

// TestSensitiveEndpointsStayProtected is also the guard against the
// IsPublicEndpoint HasSuffix footgun: if any public entry were a suffix of one
// of these procedures, IsPublicEndpoint would wrongly return true here.
func TestSensitiveEndpointsStayProtected(t *testing.T) {
	c := defaultConfig()
	for _, p := range []string{
		// Slot grid — kept private (anonymous scraping surface). Cart is
		// authenticated-only (the login wall fires at add-to-cart).
		"/booking.v1.BookingService/GetProAvailability",
		"/booking.v1.BookingService/GetCart",
		"/booking.v1.BookingService/AddCartItem",
		"/booking.v1.BookingService/RemoveCartItem",
		"/booking.v1.BookingService/UpdateCartItemSlot",
		"/booking.v1.BookingService/ClearCart",
		// Commit / identity-bound.
		"/booking.v1.BookingService/CreateBooking",
		"/booking.v1.BookingService/ConfirmBookingPayment",
		"/booking.v1.BookingService/ListMyBookings",
		"/user.v1.UserService/UpsertAddress",
		"/user.v1.UserService/DeleteAddress",
		"/user.v1.UserService/ListAddresses",
		"/user.v1.UserService/GetMe",
		"/user.v1.InternalUserService/CheckBookingAddress",
	} {
		if c.IsPublicEndpoint(p) {
			t.Errorf("SECURITY: endpoint must NOT be guest-public: %s", p)
		}
	}
}

// TestAuthEndpointsStayPublic guards the replace-not-merge footgun: editing the
// public list must never drop the auth/registration endpoints (which would lock
// everyone out of logging in).
func TestAuthEndpointsStayPublic(t *testing.T) {
	c := defaultConfig()
	for _, p := range []string{
		"/user.v1.UserService/Register",
		"/user.v1.UserService/Authenticate",
		"/user.v1.UserService/SendPhoneLoginOTP",
		"/user.v1.UserService/VerifyPhoneLoginOTP",
		"/user.v1.UserService/RefreshToken",
		"/user.v1.UserService/ValidateToken",
	} {
		if !c.IsPublicEndpoint(p) {
			t.Errorf("auth endpoint must stay public: %s", p)
		}
	}
}

// TestHealthProbesAreRateLimitExempt guards against the crash-loop footgun:
// /health and /ready must bypass the per-IP rate limiter, else the kubelet's
// probes can hit a 429 under load and the liveness failure crash-loops the pod.
func TestHealthProbesAreRateLimitExempt(t *testing.T) {
	c := &Config{RateLimitExemptPaths: discoverRateLimitExemptPaths()}
	for _, p := range []string{"/health", "/ready"} {
		if !c.IsRateLimitExempt(p) {
			t.Errorf("probe endpoint must be rate-limit exempt: %s", p)
		}
	}
}
