package marketplace

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type professionalTrackingHTTPServiceFixture struct {
	view           ProfessionalTrackingLocationView
	update         ProfessionalTrackingLocationUpdate
	arrival        ProfessionalArrivalObservationResult
	readErr        error
	submitErr      error
	arrivalErr     error
	replayed       bool
	readActor      Actor
	readOrderID    string
	readGrantID    string
	submitActor    Actor
	submitOrderID  string
	submitKey      string
	submitPoint    ProfessionalLocationPoint
	arrivalActor   Actor
	arrivalOrderID string
	arrivalKey     string
}

func (f *professionalTrackingHTTPServiceFixture) PolicyForOrder(context.Context, string, string) (ProfessionalTrackingOrderContext, ProfessionalTrackingPolicy, error) {
	return professionalTrackingOrderFixture(), validProfessionalTrackingPolicy(), nil
}

func (f *professionalTrackingHTTPServiceFixture) SubmitLocation(_ context.Context, actor Actor, orderID, idempotencyKey string, point ProfessionalLocationPoint) (ProfessionalTrackingLocationUpdate, bool, error) {
	f.submitActor, f.submitOrderID, f.submitKey, f.submitPoint = actor, orderID, idempotencyKey, point
	return f.update, f.replayed, f.submitErr
}

func (f *professionalTrackingHTTPServiceFixture) ReadLocation(_ context.Context, actor Actor, orderID, grantID string) (ProfessionalTrackingLocationView, error) {
	f.readActor, f.readOrderID, f.readGrantID = actor, orderID, grantID
	return f.view, f.readErr
}

func (f *professionalTrackingHTTPServiceFixture) RecordArrival(_ context.Context, actor Actor, orderID, idempotencyKey string) (ProfessionalArrivalObservationResult, bool, error) {
	f.arrivalActor, f.arrivalOrderID, f.arrivalKey = actor, orderID, idempotencyKey
	return f.arrival, f.replayed, f.arrivalErr
}

func professionalTrackingTestHandler(role Role, identityID string, service *professionalTrackingHTTPServiceFixture) *Handler {
	return &Handler{
		ProfessionalTracking: service,
		TestMode: true,
		TestModeRole: role,
		TestModeIdentityID: identityID,
		DefaultTenantID: "tenant-1",
	}
}

func professionalTrackingTestRequest(method, target, body string) *http.Request {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer test-session")
	return request
}

func TestProfessionalTrackingHTTPReadsAssignedCustomerAndSetsPrivateNoStore(t *testing.T) {
	service := &professionalTrackingHTTPServiceFixture{
		view: ProfessionalTrackingLocationView{
			Latitude: 23.588,
			Longitude: 58.3829,
			AccuracyMeters: 12,
			CapturedAt: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC),
			ReceivedAt: time.Date(2026, 12, 30, 12, 0, 5, 0, time.UTC),
			ExpiresAt: time.Date(2026, 12, 30, 13, 0, 5, 0, time.UTC),
		},
	}
	handler := professionalTrackingTestHandler(RoleCustomer, "customer-1", service)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, professionalTrackingTestRequest(http.MethodGet, "/v1/customer/orders/order-1/tracking", ""))

	if recorder.Code != http.StatusOK {
		t.Fatalf("GET tracking status = %d, body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Cache-Control") != "private, no-store" || recorder.Header().Get("Pragma") != "no-cache" {
		t.Fatalf("tracking response cache headers = %#v", recorder.Header())
	}
	if service.readActor != (Actor{SubjectID: "customer-1", TenantID: "tenant-1", Role: RoleCustomer}) ||
		service.readOrderID != "order-1" || service.readGrantID != "" {
		t.Fatalf("tracking read scope = actor:%#v order:%q grant:%q", service.readActor, service.readOrderID, service.readGrantID)
	}
	if !strings.Contains(recorder.Body.String(), "23.588") || !strings.Contains(recorder.Body.String(), "58.3829") {
		t.Fatalf("authorized participant response omitted the location view: %s", recorder.Body.String())
	}
}

func TestProfessionalTrackingHTTPSupportReadRequiresGrantAndPassesExactGrant(t *testing.T) {
	service := &professionalTrackingHTTPServiceFixture{
		view: ProfessionalTrackingLocationView{Latitude: 23.5, Longitude: 58.3},
	}
	handler := professionalTrackingTestHandler(RoleSupport, "support-1", service)

	missingGrant := httptest.NewRecorder()
	handler.ServeHTTP(missingGrant, professionalTrackingTestRequest(http.MethodGet, "/v1/support/orders/order-1/tracking", ""))
	if missingGrant.Code != http.StatusBadRequest {
		t.Fatalf("support read without grant status = %d, body=%s", missingGrant.Code, missingGrant.Body.String())
	}
	if service.readOrderID != "" {
		t.Fatal("support service was called without an explicit grant")
	}

	authorized := httptest.NewRecorder()
	handler.ServeHTTP(authorized, professionalTrackingTestRequest(http.MethodGet, "/v1/support/orders/order-1/tracking?grant_id=grant-1", ""))
	if authorized.Code != http.StatusOK {
		t.Fatalf("support read with grant status = %d, body=%s", authorized.Code, authorized.Body.String())
	}
	if service.readActor.Role != RoleSupport || service.readActor.SubjectID != "support-1" ||
		service.readGrantID != "grant-1" || service.readOrderID != "order-1" {
		t.Fatalf("support grant scope = actor:%#v order:%q grant:%q", service.readActor, service.readOrderID, service.readGrantID)
	}
}

func TestProfessionalTrackingHTTPRejectsWrongRoleUnknownFieldsAndDeniedReads(t *testing.T) {
	service := &professionalTrackingHTTPServiceFixture{readErr: ErrProfessionalTrackingAccessDenied}
	handler := professionalTrackingTestHandler(RoleProfessional, "professional-1", service)

	wrongRole := httptest.NewRecorder()
	handler.ServeHTTP(wrongRole, professionalTrackingTestRequest(http.MethodGet, "/v1/customer/orders/order-1/tracking", ""))
	if wrongRole.Code != http.StatusForbidden {
		t.Fatalf("wrong-role tracking read status = %d, body=%s", wrongRole.Code, wrongRole.Body.String())
	}

	denied := httptest.NewRecorder()
	handler.ServeHTTP(denied, professionalTrackingTestRequest(http.MethodGet, "/v1/professional/orders/order-1/tracking", ""))
	if denied.Code != http.StatusForbidden {
		t.Fatalf("denied tracking read status = %d, body=%s", denied.Code, denied.Body.String())
	}
	if strings.Contains(denied.Body.String(), "23.5") || strings.Contains(denied.Body.String(), "58.3") {
		t.Fatalf("denied tracking read leaked coordinates: %s", denied.Body.String())
	}

	unknownField := httptest.NewRecorder()
	request := professionalTrackingTestRequest(http.MethodPost, "/v1/professional/orders/order-1/tracking/location",
		`{"latitude":23.5,"longitude":58.3,"accuracy_meters":10,"captured_at":"2026-12-30T12:00:00Z","tenant_id":"tenant-2"}`)
	request.Header.Set("Idempotency-Key", "tracking-key-0001")
	handler.ServeHTTP(unknownField, request)
	if unknownField.Code != http.StatusBadRequest {
		t.Fatalf("unknown request field status = %d, body=%s", unknownField.Code, unknownField.Body.String())
	}
	if service.submitOrderID != "" {
		t.Fatal("tracking service was called with an untrusted tenant field")
	}
}

func TestProfessionalTrackingHTTPSubmitsLocationAndArrivalWithIdempotency(t *testing.T) {
	service := &professionalTrackingHTTPServiceFixture{
		update: ProfessionalTrackingLocationUpdate{
			ID: "update-1",
			CapturedAt: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC),
			ReceivedAt: time.Date(2026, 12, 30, 12, 0, 5, 0, time.UTC),
			ExpiresAt: time.Date(2026, 12, 30, 13, 0, 5, 0, time.UTC),
		},
		arrival: ProfessionalArrivalObservationResult{
			ObservedAt: time.Date(2026, 12, 30, 12, 20, 0, 0, time.UTC),
			DurationSeconds: 1200,
			SourceVersion: ProfessionalTrackingSourceVersion,
			ConsentPolicyVersion: "policy-v1",
		},
	}
	handler := professionalTrackingTestHandler(RoleProfessional, "professional-1", service)
	locationBody := `{"latitude":23.588,"longitude":58.3829,"accuracy_meters":12,"captured_at":"2026-12-30T12:00:00Z"}`
	location := professionalTrackingTestRequest(http.MethodPost, "/v1/professional/orders/order-1/tracking/location", locationBody)
	location.Header.Set("Idempotency-Key", "tracking-location-0001")
	locationRecorder := httptest.NewRecorder()
	handler.ServeHTTP(locationRecorder, location)

	if locationRecorder.Code != http.StatusCreated {
		t.Fatalf("location submit status = %d, body=%s", locationRecorder.Code, locationRecorder.Body.String())
	}
	if service.submitActor.Role != RoleProfessional || service.submitActor.SubjectID != "professional-1" ||
		service.submitOrderID != "order-1" || service.submitKey != "tracking-location-0001" ||
		service.submitPoint.Latitude != 23.588 || service.submitPoint.Longitude != 58.3829 {
		t.Fatalf("location submit scope = actor:%#v order:%q key:%q point:%#v", service.submitActor, service.submitOrderID, service.submitKey, service.submitPoint)
	}

	service.replayed = true
	replay := professionalTrackingTestRequest(http.MethodPost, "/v1/professional/orders/order-1/tracking/location", locationBody)
	replay.Header.Set("Idempotency-Key", "tracking-location-0001")
	replayRecorder := httptest.NewRecorder()
	handler.ServeHTTP(replayRecorder, replay)
	if replayRecorder.Code != http.StatusOK || !strings.Contains(replayRecorder.Body.String(), `"replayed":true`) {
		t.Fatalf("location replay status = %d, body=%s", replayRecorder.Code, replayRecorder.Body.String())
	}

	service.replayed = false
	arrival := professionalTrackingTestRequest(http.MethodPost, "/v1/professional/orders/order-1/tracking/arrival", "")
	arrival.Header.Set("Idempotency-Key", "tracking-arrival-0001")
	arrivalRecorder := httptest.NewRecorder()
	handler.ServeHTTP(arrivalRecorder, arrival)
	if arrivalRecorder.Code != http.StatusCreated {
		t.Fatalf("arrival observation status = %d, body=%s", arrivalRecorder.Code, arrivalRecorder.Body.String())
	}
	if service.arrivalActor.Role != RoleProfessional || service.arrivalActor.SubjectID != "professional-1" ||
		service.arrivalOrderID != "order-1" || service.arrivalKey != "tracking-arrival-0001" {
		t.Fatalf("arrival request scope = actor:%#v order:%q key:%q", service.arrivalActor, service.arrivalOrderID, service.arrivalKey)
	}
}

func TestProfessionalTrackingHTTPMapsUnavailableServiceAndRequiresConfiguration(t *testing.T) {
	service := &professionalTrackingHTTPServiceFixture{readErr: errors.New("temporary backend failure")}
	handler := professionalTrackingTestHandler(RoleCustomer, "customer-1", service)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, professionalTrackingTestRequest(http.MethodGet, "/v1/customer/orders/order-1/tracking", ""))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("unexpected backend error status = %d, body=%s", recorder.Code, recorder.Body.String())
	}

	unconfigured := httptest.NewRecorder()
	(&Handler{}).ServeHTTP(unconfigured, httptest.NewRequest(http.MethodGet, "/v1/customer/orders/order-1/tracking", nil))
	if unconfigured.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured tracking status = %d, body=%s", unconfigured.Code, unconfigured.Body.String())
	}
}
