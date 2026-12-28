package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"terraform-provider-meltcloud/internal/client"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                     = &ElasticNodePoolResource{}
	_ resource.ResourceWithImportState      = &ElasticNodePoolResource{}
	_ resource.ResourceWithConfigValidators = &ElasticNodePoolResource{}
)

func NewElasticNodePoolResource() resource.Resource {
	return &ElasticNodePoolResource{}
}

type ElasticNodePoolResource struct {
	client *client.Client
}

type ElasticNodePoolResourceModel struct {
	ID               types.Int64      `tfsdk:"id"`
	ClusterID        types.Int64      `tfsdk:"cluster_id"`
	Name             types.String     `tfsdk:"name"`
	ElasticQuotaID   types.Int64      `tfsdk:"elastic_quota_id"`
	Version          types.String     `tfsdk:"version"`
	PatchVersion     types.String     `tfsdk:"patch_version"`
	ReleaseChannel   types.String     `tfsdk:"release_channel"`
	ManualVersion    types.String     `tfsdk:"manual_version"`
	KubernetesBundle types.String     `tfsdk:"kubernetes_bundle"`
	NodeCount        types.Int64      `tfsdk:"node_count"`
	Status           types.String     `tfsdk:"status"`
	NodeConfig       *NodeConfigModel `tfsdk:"node_config"`
}

type NodeConfigModel struct {
	VCPUs     types.Int64 `tfsdk:"vcpus"`
	MemoryMiB types.Int64 `tfsdk:"memory_mib"`
	DiskGiB   types.Int64 `tfsdk:"disk_gib"`
}

func (r *ElasticNodePoolResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_elastic_node_pool"
}

const elasticNodePoolDesc = "An [Elastic Node Pool](https://docs.meltcloud.io/tasks/elastic-node-pools/create) provisions Elastic Nodes (virtual Kubernetes worker nodes) from an [Elastic Quota](https://docs.meltcloud.io/tasks/elastic-fleets/create-quota) and joins them to a Cluster."

func elasticNodePoolResourceAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": schema.Int64Attribute{
			Computed:            true,
			MarkdownDescription: "Internal ID of the Elastic Node Pool on meltcloud",
			PlanModifiers: []planmodifier.Int64{
				int64planmodifier.UseStateForUnknown(),
			},
		},
		"cluster_id": schema.Int64Attribute{
			MarkdownDescription: "ID of the cluster the node pool runs on",
			Required:            true,
			PlanModifiers: []planmodifier.Int64{
				int64planmodifier.RequiresReplace(),
			},
		},
		"name": schema.StringAttribute{
			MarkdownDescription: "Name of the Elastic Node Pool",
			Required:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
			},
		},
		"elastic_quota_id": schema.Int64Attribute{
			MarkdownDescription: "ID of the Elastic Quota backing the node pool",
			Required:            true,
			PlanModifiers: []planmodifier.Int64{
				int64planmodifier.RequiresReplace(),
			},
		},
		"version": versionAttribute("Kubernetes minor version of the Elastic Node Pool nodes (Kubelet)"),
		"patch_version": schema.StringAttribute{
			MarkdownDescription: "Kubernetes patch version of the Elastic Node Pool nodes (Kubelet)",
			Computed:            true,
		},
		"release_channel": releaseChannelAttribute("A new pool without a channel follows the channel of its Cluster, " +
			"or the installation's default channel if the Cluster is pinned."),
		"manual_version":    manualVersionAttribute(),
		"kubernetes_bundle": kubernetesBundleAttribute(),
		"node_count": schema.Int64Attribute{
			MarkdownDescription: "Number of nodes in the node pool",
			Required:            true,
		},
		"status": schema.StringAttribute{
			MarkdownDescription: rolloutStatusDesc("Elastic Node Pool", elasticNodePoolFailedStatuses) + poolRetryDesc(elasticNodePoolRecovery),
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				retryFailedRollout(elasticNodePoolFailedStatuses),
			},
		},
		"node_config": schema.SingleNestedAttribute{
			MarkdownDescription: "Per-node resource configuration",
			Required:            true,
			Attributes:          nodeConfigAttributes(),
		},
	}
}

func nodeConfigAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"vcpus": schema.Int64Attribute{
			MarkdownDescription: "Number of vCPUs per node",
			Required:            true,
		},
		"memory_mib": schema.Int64Attribute{
			MarkdownDescription: "Memory in MiB per node",
			Required:            true,
		},
		"disk_gib": schema.Int64Attribute{
			MarkdownDescription: "Disk in GiB per node",
			Required:            true,
		},
	}
}

func (r *ElasticNodePoolResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: elasticNodePoolDesc + "\n\n" +
			"~> Be aware that changing the `version`, `release_channel` or `manual_version` will be rolled out to all nodes of the Elastic Node Pool immediately.",
		Attributes: elasticNodePoolResourceAttributes(),
	}
}

func (r *ElasticNodePoolResource) ConfigValidators(ctx context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{releaseChannelValidator{}}
}

func (r *ElasticNodePoolResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Resource Configure Type",
			fmt.Sprintf("Expected client.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)
		return
	}

	r.client = c
}

func (r *ElasticNodePoolResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ElasticNodePoolResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	input := &client.ElasticNodePoolCreateInput{
		Name:           data.Name.ValueString(),
		ElasticQuotaID: data.ElasticQuotaID.ValueInt64(),
		NodeCount:      data.NodeCount.ValueInt64(),
		NodeVCPUs:      data.NodeConfig.VCPUs.ValueInt64(),
		NodeMemoryMiB:  data.NodeConfig.MemoryMiB.ValueInt64(),
		NodeDiskGiB:    data.NodeConfig.DiskGiB.ValueInt64(),
		Version:        data.Version.ValueString(),
		ReleaseChannel: data.ReleaseChannel.ValueString(),
		ManualVersion:  optionalString(data.ManualVersion),
	}

	result, err := r.client.ElasticNodePool().Create(ctx, data.ClusterID.ValueInt64(), input)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create elastic node pool, got error: %s", err))
		return
	}

	// Saved before waiting, so a pool whose creation fails or is interrupted stays in the state, tainted.
	data.ID = types.Int64Value(result.ElasticNodePool.ID)
	setElasticNodePoolVersions(result.ElasticNodePool, &data)
	data.Status = types.StringValue(result.ElasticNodePool.Status)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if result.Operation != nil {
		_, err = r.client.Operation().PollUntilDone(ctx, result.Operation.ID)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create elastic node pool, got error: %s", err))
			r.refreshState(ctx, &resp.State, &data)
			return
		}

		result, err = r.client.ElasticNodePool().Get(ctx, data.ClusterID.ValueInt64(), data.ID.ValueInt64())
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read elastic node pool, got error: %s", err))
			return
		}
	}
	setElasticNodePoolVersions(result.ElasticNodePool, &data)
	data.Status = types.StringValue(result.ElasticNodePool.Status)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ElasticNodePoolResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ElasticNodePoolResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	result, err := r.client.ElasticNodePool().Get(ctx, data.ClusterID.ValueInt64(), data.ID.ValueInt64())
	if err != nil {
		if err.HTTPStatusCode == 404 {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read elastic node pool, got error: %s", err))
		return
	}

	setElasticNodePoolValues(result.ElasticNodePool, &data)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// refreshState stores the pool as it is after a failed operation, so the state shows the failed status.
// It keeps the state as it is if the pool cannot be read, e.g. after the apply was interrupted.
func (r *ElasticNodePoolResource) refreshState(ctx context.Context, state *tfsdk.State, data *ElasticNodePoolResourceModel) {
	result, err := r.client.ElasticNodePool().Get(ctx, data.ClusterID.ValueInt64(), data.ID.ValueInt64())
	if err != nil {
		return
	}
	setElasticNodePoolValues(result.ElasticNodePool, data)
	// Errors setting the state would only hide the error of the operation.
	_ = state.Set(ctx, data)
}

func setElasticNodePoolValues(result *client.ElasticNodePool, data *ElasticNodePoolResourceModel) {
	data.Name = types.StringValue(result.Name)
	data.ElasticQuotaID = types.Int64Value(result.ElasticQuotaID)
	data.NodeCount = types.Int64Value(result.NodeCount)
	setElasticNodePoolVersions(result, data)
	data.Status = types.StringValue(result.Status)
	data.NodeConfig = &NodeConfigModel{
		VCPUs:     types.Int64Value(result.NodeVCPUs),
		MemoryMiB: types.Int64Value(result.NodeMemoryMiB),
		DiskGiB:   types.Int64Value(result.NodeDiskGiB),
	}
}

func (r *ElasticNodePoolResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data ElasticNodePoolResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	input := &client.ElasticNodePoolUpdateInput{
		NodeCount:      data.NodeCount.ValueInt64(),
		NodeVCPUs:      data.NodeConfig.VCPUs.ValueInt64(),
		NodeMemoryMiB:  data.NodeConfig.MemoryMiB.ValueInt64(),
		NodeDiskGiB:    data.NodeConfig.DiskGiB.ValueInt64(),
		Version:        data.Version.ValueString(),
		ReleaseChannel: data.ReleaseChannel.ValueString(),
		ManualVersion:  optionalString(data.ManualVersion),
	}

	result, err := r.client.ElasticNodePool().Update(ctx, data.ClusterID.ValueInt64(), data.ID.ValueInt64(), input)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update elastic node pool, got error: %s", err))
		return
	}

	if result.Operation != nil {
		_, err = r.client.Operation().PollUntilDone(ctx, result.Operation.ID)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update elastic node pool, got error: %s", err))
			r.refreshState(ctx, &resp.State, &data)
			return
		}

		result, err = r.client.ElasticNodePool().Get(ctx, data.ClusterID.ValueInt64(), data.ID.ValueInt64())
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read elastic node pool, got error: %s", err))
			return
		}
	}
	setElasticNodePoolVersions(result.ElasticNodePool, &data)
	data.Status = types.StringValue(result.ElasticNodePool.Status)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)

	if status := result.ElasticNodePool.Status; slices.Contains(elasticNodePoolFailedStatuses, status) {
		resp.Diagnostics.AddError("Rollout Not Retried", rolloutNotRetriedError("Elastic Node Pool", status, elasticNodePoolRecovery,
			fmt.Sprintf("%s/ui/orgs/%s/clusters/%d/elastic_node_pools/%d/revisions",
				r.client.Endpoint, r.client.Organization, data.ClusterID.ValueInt64(), data.ID.ValueInt64())))
	}
}

func setElasticNodePoolVersions(result *client.ElasticNodePool, data *ElasticNodePoolResourceModel) {
	data.Version = types.StringValue(result.Version)
	data.PatchVersion = types.StringValue(result.PatchVersion)
	data.ReleaseChannel = types.StringValue(result.ReleaseChannel)
	data.ManualVersion = types.StringPointerValue(result.ManualVersion)
	data.KubernetesBundle = types.StringValue(result.KubernetesBundle)
}

func (r *ElasticNodePoolResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ElasticNodePoolResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	result, err := r.client.ElasticNodePool().Delete(ctx, data.ClusterID.ValueInt64(), data.ID.ValueInt64())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete elastic node pool, got error: %s", err))
		return
	}

	if result.Operation != nil {
		_, err = r.client.Operation().PollUntilDone(ctx, result.Operation.ID)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete elastic node pool, got error: %s", err))
			return
		}
	}
}

var elasticNodePoolImportIDPattern = regexp.MustCompile(`clusters/(\d+)/elastic_node_pools/(\d+)`)

func (r *ElasticNodePoolResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	match := elasticNodePoolImportIDPattern.FindStringSubmatch(req.ID)
	if len(match) != 3 {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("ID does not follow format: %s", elasticNodePoolImportIDPattern.String()))
		return
	}

	clusterID, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Invalid cluster ID: %s", err))
		return
	}

	id, err := strconv.ParseInt(match[2], 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Invalid ID: %s", err))
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster_id"), clusterID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
