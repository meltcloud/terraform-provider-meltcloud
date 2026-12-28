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
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ resource.Resource                     = &MachinePoolResource{}
	_ resource.ResourceWithImportState      = &MachinePoolResource{}
	_ resource.ResourceWithConfigValidators = &MachinePoolResource{}
)

func NewMachinePoolResource() resource.Resource {
	return &MachinePoolResource{}
}

// MachinePoolResource defines the resource implementation.
type MachinePoolResource struct {
	client *client.Client
}

// MachinePoolResourceModel describes the resource data model.
type MachinePoolResourceModel struct {
	ID               types.Int64  `tfsdk:"id"`
	ClusterId        types.Int64  `tfsdk:"cluster_id"`
	Name             types.String `tfsdk:"name"`
	Version          types.String `tfsdk:"version"`
	PatchVersion     types.String `tfsdk:"patch_version"`
	ReleaseChannel   types.String `tfsdk:"release_channel"`
	ManualVersion    types.String `tfsdk:"manual_version"`
	KubernetesBundle types.String `tfsdk:"kubernetes_bundle"`
	Status           types.String `tfsdk:"status"`
}

func (r *MachinePoolResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_machine_pool"
}

const machinePoolDesc = "A [Machine Pool](https://docs.meltcloud.io/concepts/machine-pools) is an **update domain**: a group of " +
	"[Machines](https://docs.meltcloud.io/concepts/machines) that run the same Kubernetes version and are updated together, " +
	"one after another, so the workloads on them stay up."

func machinePoolResourceAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": schema.Int64Attribute{
			Computed:            true,
			MarkdownDescription: "Internal ID of the Machine Pool on meltcloud",
			PlanModifiers: []planmodifier.Int64{
				int64planmodifier.UseStateForUnknown(),
			},
		},
		"cluster_id": schema.Int64Attribute{
			MarkdownDescription: "ID of the associated cluster",
			Required:            true,
			PlanModifiers: []planmodifier.Int64{
				int64planmodifier.RequiresReplace(),
			},
		},
		"name": schema.StringAttribute{
			MarkdownDescription: "Name of the machine pool",
			Required:            true,
		},
		"version": versionAttribute("Kubernetes minor version of the machine pool (Kubelet)"),
		"patch_version": schema.StringAttribute{
			MarkdownDescription: "Kubernetes patch version of the machine pool (Kubelet)",
			Computed:            true,
		},
		"release_channel": releaseChannelAttribute("A new pool without a channel follows the channel of its Cluster, " +
			"or the installation's default channel if the Cluster is pinned."),
		"manual_version":    manualVersionAttribute(),
		"kubernetes_bundle": kubernetesBundleAttribute(),
		"status": schema.StringAttribute{
			MarkdownDescription: rolloutStatusDesc("Machine Pool", machinePoolFailedStatuses) + poolRetryDesc(machinePoolRecovery),
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				retryFailedRollout(machinePoolFailedStatuses),
			},
		},
	}
}

func (r *MachinePoolResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: machinePoolDesc + "\n\n" +
			"~> Be aware that changing the `version`, `release_channel` or `manual_version` will cause a new [Revision that will be rolled out immediately, causing a reboot of all Machines](https://docs.meltcloud.io/tasks/machine-pools/upgrade).",

		Attributes: machinePoolResourceAttributes(),
	}
}

func (r *MachinePoolResource) ConfigValidators(ctx context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{releaseChannelValidator{}}
}

func (r *MachinePoolResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	// Prevent panic if the provider has not been configured.
	if req.ProviderData == nil {
		return
	}

	client, ok := req.ProviderData.(*client.Client)

	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected client.Client, got: %T. Please report this issue to the provider developers.", req.ProviderData),
		)

		return
	}

	r.client = client
}

func (r *MachinePoolResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data MachinePoolResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	machinePoolCreateInput := &client.MachinePoolCreateInput{
		Name:           data.Name.ValueString(),
		UserVersion:    data.Version.ValueString(),
		ReleaseChannel: data.ReleaseChannel.ValueString(),
		ManualVersion:  optionalString(data.ManualVersion),
	}

	result, err := r.client.MachinePool().Create(ctx, data.ClusterId.ValueInt64(), machinePoolCreateInput)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create machine pool, got error: %s", err))
		return
	}

	data.ID = types.Int64Value(result.MachinePool.ID)
	setMachinePoolValues(result.MachinePool, &data)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *MachinePoolResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data MachinePoolResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	result, err := r.client.MachinePool().Get(ctx, data.ClusterId.ValueInt64(), data.ID.ValueInt64())
	if err != nil {
		if err.HTTPStatusCode == 404 {
			resp.State.RemoveResource(ctx)
			return
		}

		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read machine pool, got error: %s", err))
		return
	}

	data.Name = types.StringValue(result.MachinePool.Name)
	setMachinePoolValues(result.MachinePool, &data)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *MachinePoolResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data MachinePoolResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	machinePoolUpdateInput := &client.MachinePoolUpdateInput{
		Name:           data.Name.ValueString(),
		UserVersion:    data.Version.ValueString(),
		ReleaseChannel: data.ReleaseChannel.ValueString(),
		ManualVersion:  optionalString(data.ManualVersion),
	}

	result, err := r.client.MachinePool().Update(ctx, data.ClusterId.ValueInt64(), data.ID.ValueInt64(), machinePoolUpdateInput)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update machine pool, got error: %s", err))
		return
	}

	if result.Operation != nil {
		_, err = r.client.Operation().PollUntilDone(ctx, result.Operation.ID)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update machine pool, got error: %s", err))
			// Stores the failed status, if the pool can still be read. Errors doing so would only hide the one above.
			if result, err := r.client.MachinePool().Get(ctx, data.ClusterId.ValueInt64(), data.ID.ValueInt64()); err == nil {
				setMachinePoolValues(result.MachinePool, &data)
				_ = resp.State.Set(ctx, &data)
			}
			return
		}

		result, err = r.client.MachinePool().Get(ctx, data.ClusterId.ValueInt64(), data.ID.ValueInt64())
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read machine pool, got error: %s", err))
			return
		}
	}
	setMachinePoolValues(result.MachinePool, &data)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)

	if status := result.MachinePool.Status; slices.Contains(machinePoolFailedStatuses, status) {
		resp.Diagnostics.AddError("Rollout Not Retried", rolloutNotRetriedError("Machine Pool", status, machinePoolRecovery,
			fmt.Sprintf("%s/ui/orgs/%s/clusters/%d/machine_pools/%d/revisions",
				r.client.Endpoint, r.client.Organization, data.ClusterId.ValueInt64(), data.ID.ValueInt64())))
	}
}

func setMachinePoolValues(result *client.MachinePool, data *MachinePoolResourceModel) {
	data.Version = types.StringValue(result.UserVersion)
	data.PatchVersion = types.StringValue(result.PatchVersion)
	data.ReleaseChannel = types.StringValue(result.ReleaseChannel)
	data.ManualVersion = types.StringPointerValue(result.ManualVersion)
	data.KubernetesBundle = types.StringValue(result.KubernetesBundle)
	data.Status = types.StringValue(result.Status)
}

func (r *MachinePoolResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data MachinePoolResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	_, err := r.client.MachinePool().Delete(ctx, data.ClusterId.ValueInt64(), data.ID.ValueInt64())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete machine pool, got error: %s", err))
		return
	}
}

var machinePoolImportIDPattern = regexp.MustCompile(`clusters/(\d+)/machine_pools/(\d+)`)

func (r *MachinePoolResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	match := machinePoolImportIDPattern.FindStringSubmatch(req.ID)
	if len(match) != 3 {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("ID does not follow format: %s", machinePoolImportIDPattern.String()))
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

	if resp.Diagnostics.HasError() {
		return
	}
}
