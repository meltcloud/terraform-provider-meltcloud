package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"terraform-provider-meltcloud/internal/client"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestRetryFailedRollout(t *testing.T) {
	ctx := context.Background()
	s := schema.Schema{Attributes: map[string]schema.Attribute{
		"status": schema.StringAttribute{Computed: true},
	}}
	plan := tfsdk.Plan{
		Schema: s,
		Raw: tftypes.NewValue(s.Type().TerraformType(ctx), map[string]tftypes.Value{
			"status": tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		}),
	}
	destroyPlan := tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}

	cases := []struct {
		name  string
		plan  tfsdk.Plan
		state types.String
		want  types.String
	}{
		{"new resource", plan, types.StringNull(), types.StringUnknown()},
		{"ready", plan, types.StringValue("ready"), types.StringValue("ready")},
		{"updating", plan, types.StringValue("updating"), types.StringValue("updating")},
		{"update failed", plan, types.StringValue("update_failed"), types.StringUnknown()},
		{"update cancelled", plan, types.StringValue("update_cancelled"), types.StringUnknown()},
		{"destroy", destroyPlan, types.StringValue("update_failed"), types.StringValue("update_failed")},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// Without changes, the framework plans a computed attribute as its state.
			planValue := c.state
			if c.state.IsNull() {
				planValue = types.StringUnknown()
			}
			req := planmodifier.StringRequest{
				Path: path.Root("status"), ConfigValue: types.StringNull(), StateValue: c.state,
				PlanValue: planValue, Plan: c.plan,
			}
			resp := &planmodifier.StringResponse{PlanValue: req.PlanValue}

			retryFailedRollout(machinePoolFailedStatuses).PlanModifyString(ctx, req, resp)

			if !resp.PlanValue.Equal(c.want) {
				t.Errorf("got %s, want %s", resp.PlanValue, c.want)
			}
		})
	}
}

// Every resource whose failed rollouts are retried carries the modifier on its status.
func TestStatusAttributesRetryFailedRollouts(t *testing.T) {
	cases := map[string]schema.Attribute{
		"cluster":           clusterResourceAttributes()["control_plane_status"],
		"machine pool":      machinePoolResourceAttributes()["status"],
		"elastic node pool": elasticNodePoolResourceAttributes()["status"],
	}
	for name, attr := range cases {
		status, ok := attr.(schema.StringAttribute)
		if !ok {
			t.Errorf("%s: status is a %T, want a string attribute", name, attr)
			continue
		}
		found := false
		for _, m := range status.PlanModifiers {
			if _, ok := m.(retryFailedRolloutModifier); ok {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: status has no retryFailedRollout modifier", name)
		}
	}
}

type fakeRoute struct {
	status int
	body   any
}

// fakeFoundry answers "METHOD path" (path relative to the organization) with the given routes.
func fakeFoundry(t *testing.T, routes map[string]fakeRoute) *client.Client {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, relative, _ := strings.Cut(r.URL.Path, "/orgs/org/")
		key := r.Method + " " + relative
		route, ok := routes[key]
		if !ok {
			t.Errorf("unexpected request %s", key)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(route.status)
		_ = json.NewEncoder(w).Encode(route.body)
	}))
	t.Cleanup(server.Close)
	return client.New(server.URL, "org", "key", nil)
}

// fakeCluster is pinned to a manual version, as in plannedCluster.
func fakeCluster(status string) map[string]any {
	return map[string]any{
		"id": 7, "name": "c", "control_plane_status": status, "user_version": "1.34", "patch_version": "1.34.8",
		"release_channel": "manual", "manual_version": "1.34.8-melt.32", "kubernetes_bundle": "1.34.8-melt.32",
		"kubeconfig": "", "kubeconfig_user": "", "pod_cidr": "10.0.0.0/16", "service_cidr": "10.1.0.0/16",
		"dns_service_ip": "10.1.0.10", "addon_kube_proxy": true, "addon_core_dns": true, "high_availability": false,
	}
}

var failedOperation = fakeRoute{http.StatusOK, map[string]any{
	"operation": map[string]any{"id": 1, "status": "retryable_internal_error"},
}}

func clusterSchema(ctx context.Context) schema.Schema {
	var resp resource.SchemaResponse
	(&ClusterResource{}).Schema(ctx, resource.SchemaRequest{}, &resp)
	return resp.Schema
}

func clusterPlan(ctx context.Context, t *testing.T, s schema.Schema, data ClusterResourceModel) tfsdk.Plan {
	plan := tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	if diags := plan.Set(ctx, &data); diags.HasError() {
		t.Fatalf("setting plan: %v", diags)
	}
	return plan
}

func plannedCluster(t *testing.T, s schema.Schema) ClusterResourceModel {
	kubeConfigType, ok := s.Attributes["kubeconfig"].GetType().(types.ObjectType)
	if !ok {
		t.Fatalf("kubeconfig is a %s, want an object", s.Attributes["kubeconfig"].GetType())
	}
	return ClusterResourceModel{
		ID:                 types.Int64Unknown(),
		Name:               types.StringValue("c"),
		ControlPlaneStatus: types.StringUnknown(),
		Version:            types.StringValue("1.34"),
		PatchVersion:       types.StringUnknown(),
		ReleaseChannel:     types.StringValue("manual"),
		ManualVersion:      types.StringValue("1.34.8-melt.32"),
		KubernetesBundle:   types.StringUnknown(),
		PodCIDR:            types.StringUnknown(),
		ServiceCIDR:        types.StringUnknown(),
		DNSServiceIP:       types.StringUnknown(),
		AddonKubeProxy:     types.BoolValue(true),
		AddonCoreDNS:       types.BoolValue(true),
		HighAvailability:   types.BoolValue(false),
		KubeConfigRaw:      types.StringUnknown(),
		KubeConfig:         types.ObjectUnknown(kubeConfigType.AttrTypes),
		KubeConfigUserRaw:  types.StringUnknown(),
	}
}

// A cluster whose creation fails is kept in the state, so Terraform taints it instead of creating another.
// It takes one poll interval.
func TestClusterCreateKeepsTheClusterWhenTheOperationFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := &ClusterResource{client: fakeFoundry(t, map[string]fakeRoute{
		"POST clusters": {http.StatusAccepted, map[string]any{
			"cluster":   fakeCluster("pending"),
			"operation": map[string]any{"id": 1, "status": "pending"},
		}},
		"GET operations/1": failedOperation,
		"GET clusters/7":   {http.StatusOK, map[string]any{"cluster": fakeCluster("pending")}},
	})}

	s := clusterSchema(ctx)
	resp := &resource.CreateResponse{State: tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}}
	r.Create(ctx, resource.CreateRequest{Plan: clusterPlan(ctx, t, s, plannedCluster(t, s))}, resp)

	if !resp.Diagnostics.HasError() {
		t.Fatal("got no error, want the failed operation")
	}
	var id types.Int64
	resp.State.GetAttribute(ctx, path.Root("id"), &id)
	if id.ValueInt64() != 7 {
		t.Errorf("got id %s in the state, want 7", id)
	}
	if !resp.State.Raw.IsFullyKnown() {
		t.Error("the state holds unknown values")
	}
}

// A failed update stores the failed status, so the next plan retries the rollout.
// It takes one poll interval.
func TestClusterUpdateStoresTheFailedStatus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r := &ClusterResource{client: fakeFoundry(t, map[string]fakeRoute{
		"PUT clusters/7": {http.StatusAccepted, map[string]any{
			"cluster":   fakeCluster("updating"),
			"operation": map[string]any{"id": 1, "status": "pending"},
		}},
		"GET operations/1": failedOperation,
		"GET clusters/7":   {http.StatusOK, map[string]any{"cluster": fakeCluster("update_cancelled")}},
	})}

	s := clusterSchema(ctx)
	planned := plannedCluster(t, s)
	planned.ID = types.Int64Value(7)
	prior := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	resp := &resource.UpdateResponse{State: prior}
	r.Update(ctx, resource.UpdateRequest{Plan: clusterPlan(ctx, t, s, planned), State: prior}, resp)

	if !resp.Diagnostics.HasError() {
		t.Fatal("got no error, want the failed operation")
	}
	var status types.String
	resp.State.GetAttribute(ctx, path.Root("control_plane_status"), &status)
	if status.ValueString() != "update_cancelled" {
		t.Errorf("got control_plane_status %s in the state, want update_cancelled", status)
	}
}

// Foundry rolls out nothing for a pool whose configuration did not change since its failed rollout.
func TestElasticNodePoolUpdateFailsWhenTheRolloutIsNotRetried(t *testing.T) {
	ctx := context.Background()
	pool := map[string]any{
		"id": 3, "name": "p", "status": "update_failed", "cluster_id": 7, "elastic_quota_id": 2, "node_count": 1,
		"node_vcpus": 2, "node_memory_mib": 2048, "node_disk_gib": 20, "version": "1.34", "patch_version": "1.34.8",
		"release_channel": "stable", "manual_version": nil, "kubernetes_bundle": "1.34.8-melt.32",
	}
	r := &ElasticNodePoolResource{client: fakeFoundry(t, map[string]fakeRoute{
		"PUT clusters/7/elastic_node_pools/3": {http.StatusOK, map[string]any{"elastic_node_pool": pool}},
	})}

	var schemaResp resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schemaResp)
	s := schemaResp.Schema
	plan := tfsdk.Plan{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	plan.Set(ctx, &ElasticNodePoolResourceModel{
		ID: types.Int64Value(3), ClusterID: types.Int64Value(7), Name: types.StringValue("p"),
		ElasticQuotaID: types.Int64Value(2), Version: types.StringValue("1.34"), PatchVersion: types.StringUnknown(),
		ReleaseChannel: types.StringValue("stable"), ManualVersion: types.StringNull(),
		KubernetesBundle: types.StringUnknown(), NodeCount: types.Int64Value(1), Status: types.StringUnknown(),
		NodeConfig: &NodeConfigModel{VCPUs: types.Int64Value(2), MemoryMiB: types.Int64Value(2048), DiskGiB: types.Int64Value(20)},
	})
	prior := tfsdk.State{Schema: s, Raw: tftypes.NewValue(s.Type().TerraformType(ctx), nil)}
	resp := &resource.UpdateResponse{State: prior}
	r.Update(ctx, resource.UpdateRequest{Plan: plan, State: prior}, resp)

	if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != "Rollout Not Retried" {
		t.Fatalf("got %v, want a Rollout Not Retried error", resp.Diagnostics)
	}
	var status types.String
	resp.State.GetAttribute(ctx, path.Root("status"), &status)
	if status.ValueString() != "update_failed" {
		t.Errorf("got status %s in the state, want update_failed", status)
	}
}
