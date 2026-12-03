package b2bintegration

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mojtaba-arvin/ai-service-marketplace/apps/api/internal/outbox"
)

func TestMountedFileSecretResolverReadsRotatedVersionAndRejectsUnsafeFiles(t *testing.T) {
	directory:=t.TempDir()
	resolver:=MountedFileSecretResolver{Directory:directory}
	secretV1:=[]byte("first-rotated-webhook-secret-with-at-least-32-bytes")
	write:=func(version string,secret []byte) {
		t.Helper()
		payload,err:=json.Marshal(mountedWebhookSecret{Version:version,Value:base64.StdEncoding.EncodeToString(secret)})
		if err!=nil { t.Fatal(err) }
		path:=filepath.Join(directory,"subscription-001.json")
		if err=os.WriteFile(path,payload,0600);err!=nil { t.Fatal(err) }
	}
	write("v1",secretV1)
	current,err:=resolver.Current(context.Background(),"subscription-001")
	if err!=nil||current.Version!="v1"||string(current.Value)!=string(secretV1) {
		t.Fatalf("read current mounted secret: version=%q err=%v",current.Version,err)
	}
	zeroSecret(current.Value)
	secretV2:=[]byte("second-rotated-webhook-secret-with-at-least-32-bytes")
	write("v2",secretV2)
	current,err=resolver.Current(context.Background(),"subscription-001")
	if err!=nil||current.Version!="v2"||string(current.Value)!=string(secretV2) {
		t.Fatalf("read rotated mounted secret: version=%q err=%v",current.Version,err)
	}
	zeroSecret(current.Value)
	if _,err=resolver.Current(context.Background(),"../escape");!errors.Is(err,ErrSecretUnavailable) {
		t.Fatalf("path traversal subscription ID was accepted: %v",err)
	}
	path:=filepath.Join(directory,"subscription-001.json")
	if err=os.Chmod(path,0666);err!=nil { t.Fatal(err) }
	if _,err=resolver.Current(context.Background(),"subscription-001");!errors.Is(err,ErrSecretUnavailable) {
		t.Fatalf("world-writable secret file was accepted: %v",err)
	}
	if err=os.Remove(path);err!=nil { t.Fatal(err) }
	target:=filepath.Join(directory,"target.json")
	if err=os.WriteFile(target,[]byte(`{"version":"v3","value_base64":"YWJjZGVmZ2hpamtsbW5vcHFyc3R1dnd4eXo="}`),0600);err!=nil { t.Fatal(err) }
	if err=os.Symlink(target,path);err!=nil { t.Fatal(err) }
	if _,err=resolver.Current(context.Background(),"subscription-001");!errors.Is(err,ErrSecretUnavailable) {
		t.Fatalf("symlinked secret file was accepted: %v",err)
	}
}

type fakeWebhookDNSResolver struct {
	ips []net.IPAddr
	err error
}

func (f fakeWebhookDNSResolver) LookupIPAddr(context.Context,string) ([]net.IPAddr,error) {
	return f.ips,f.err
}

func TestPublicHTTPSPolicyRejectsPrivateAndNonHTTPSDestinations(t *testing.T) {
	policy:=PublicHTTPSPolicy{}
	for _,raw:=range []string{
		"http://example.com/webhook",
		"https://localhost/webhook",
		"https://127.0.0.1/webhook",
		"https://10.0.0.1/webhook",
		"https://[::1]/webhook",
		"https://example.local/webhook",
		"https://example.com:8443/webhook",
	} {
		t.Run(raw,func(t *testing.T){
			u,err:=url.Parse(raw)
			if err!=nil { t.Fatal(err) }
			if err=policy.Validate(context.Background(),*u);!errors.Is(err,ErrDeliveryInvalid) {
				t.Fatalf("unsafe endpoint was accepted: %v",err)
			}
		})
	}
	for _,raw:=range []string{"192.168.1.1","100.64.0.1","198.51.100.1","2001:db8::1","fc00::1","fe80::1","64:ff9b::7f00:1","2002::7f00:1"} {
		ip:=net.ParseIP(raw)
		if publicWebhookIP(ip) { t.Fatalf("reserved/private IP %s was treated as public",raw) }
	}
	if !publicWebhookIP(net.ParseIP("8.8.8.8")) { t.Fatal("public unicast IP was rejected") }
}

func TestPublicHTTPSPolicyRetriesTemporaryDNSFailuresButRejectsPrivateDNS(t *testing.T) {
	endpoint,err:=url.Parse("https://receiver.example.com/webhook")
	if err!=nil { t.Fatal(err) }
	temporary:=PublicHTTPSPolicy{Resolver:fakeWebhookDNSResolver{err:errors.New("temporary DNS outage")}}
	if err=temporary.Validate(context.Background(),*endpoint);!errors.Is(err,ErrEndpointResolution) {
		t.Fatalf("temporary DNS failure should be retryable: %v",err)
	}
	private:=PublicHTTPSPolicy{Resolver:fakeWebhookDNSResolver{ips:[]net.IPAddr{{IP:net.ParseIP("10.1.2.3")}}}}
	if err=private.Validate(context.Background(),*endpoint);!errors.Is(err,ErrDeliveryInvalid) {
		t.Fatalf("private DNS result must be permanently rejected: %v",err)
	}
	public:=PublicHTTPSPolicy{Resolver:fakeWebhookDNSResolver{ips:[]net.IPAddr{{IP:net.ParseIP("8.8.8.8")}}}}
	if err=public.Validate(context.Background(),*endpoint);err!=nil {
		t.Fatalf("public DNS result should be accepted: %v",err)
	}
}

func TestCanonicalPayloadValidatorRequiresApprovedMinimizedV1Envelope(t *testing.T) {
	validator:=CanonicalPayloadValidator{AllowedEventTypes:map[string]struct{}{"order.scheduled":{}}}
	event:=outbox.DomainEvent{
		ID:"evt-001",Type:"order.scheduled",Version:1,OccurredAt:time.Now().UTC(),
		TenantID:"tenant-001",Aggregate:outbox.EventAggregate{Type:"order",ID:"order-001"},
		Data:json.RawMessage(`{"order_id":"order-001","status":"scheduled"}`),
	}
	payload,err:=json.Marshal(event)
	if err!=nil { t.Fatal(err) }
	if err=validator.Validate(context.Background(),event.Type,"1",payload);err!=nil {
		t.Fatalf("valid canonical event rejected: %v",err)
	}
	delivery:=Delivery{TenantID:event.TenantID,EventID:event.ID,EventType:event.Type,SchemaVersion:"1",Payload:payload}
	if err=validator.ValidateDelivery(context.Background(),delivery);err!=nil { t.Fatalf("valid delivery envelope rejected: %v",err) }
	wrongTenant:=delivery
	wrongTenant.TenantID="other-tenant"
	if err=validator.ValidateDelivery(context.Background(),wrongTenant);!errors.Is(err,ErrDeliveryInvalid) { t.Fatalf("cross-tenant delivery payload accepted: %v",err) }
	wrongEvent:=delivery
	wrongEvent.EventID="different-event"
	if err=validator.ValidateDelivery(context.Background(),wrongEvent);!errors.Is(err,ErrDeliveryInvalid) { t.Fatalf("mismatched delivery event ID accepted: %v",err) }
	if err=validator.Validate(context.Background(),event.Type,"v1",payload);!errors.Is(err,ErrDeliveryInvalid) {
		t.Fatalf("wrong schema version accepted: %v",err)
	}
	if err=validator.Validate(context.Background(),"identity.phone_verified","1",payload);!errors.Is(err,ErrDeliveryInvalid) {
		t.Fatalf("unapproved event type accepted: %v",err)
	}
	private:=event
	private.Data=json.RawMessage(`{"order_id":"order-001","email":"customer@example.com"}`)
	privatePayload,_:=json.Marshal(private)
	if err=validator.Validate(context.Background(),private.Type,"1",privatePayload);!errors.Is(err,ErrDeliveryInvalid) {
		t.Fatalf("PII-bearing event payload accepted: %v",err)
	}
}

type fixedEndpointPolicy struct { err error }

func (f fixedEndpointPolicy) Validate(context.Context,url.URL) error { return f.err }

func TestDeliveryWorkerRetriesTemporaryEndpointResolutionFailure(t *testing.T) {
	worker:=DeliveryWorker{Endpoints:fixedEndpointPolicy{err:ErrEndpointResolution}}
	_,category,err:=worker.send(context.Background(),Subscription{Endpoint:"https://receiver.example.com/webhook"},
		Delivery{EventID:"evt-001",Payload:[]byte(`{}`)},Secret{},time.Now().UTC())
	if category!="transient_failure"||err==nil {
		t.Fatalf("temporary DNS failure should schedule retry, category=%q err=%v",category,err)
	}
	worker.Endpoints=fixedEndpointPolicy{err:ErrDeliveryInvalid}
	_,category,err=worker.send(context.Background(),Subscription{Endpoint:"https://receiver.example.com/webhook"},
		Delivery{EventID:"evt-001",Payload:[]byte(`{}`)},Secret{},time.Now().UTC())
	if category!="permanent_failure"||err==nil {
		t.Fatalf("unsafe endpoint should be permanent, category=%q err=%v",category,err)
	}
}
