package provider

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"terraform-provider-meltcloud/internal/client"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &ElasticFleetResource{}
	_ resource.ResourceWithImportState = &ElasticFleetResource{}
)

func NewElasticFleetResource() resource.Resource {
	return &ElasticFleetResource{}
}

type ElasticFleetResource struct {
	client *client.Client
}

type ElasticFleetResourceModel struct {
	ID        types.Int64  `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	ClusterID types.Int64  `tfsdk:"cluster_id"`
	Status    types.String `tfsdk:"status"`
}

func (r *ElasticFleetResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_elastic_fleet"
}

const elasticFleetDesc = "An [Elastic Fleet](https://docs.meltcloud.io/concepts/elastic-node-pools#elastic-fleet) turns a Machine Pool into virtualization capacity. Resources can be allocated to organizations via [Elastic Quotas](https://docs.meltcloud.io/tasks/elastic-fleets/create-quota), and Elastic Nodes (virtual Kubernetes worker nodes) can be added to Clusters via [Elastic Node Pools](https://docs.meltcloud.io/tasks/elastic-node-pools/create)."

func elasticFleetResourceAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": schema.Int64Attribute{
			Computed:            true,
			MarkdownDescription: "Internal ID of the Elastic Fleet on meltcloud",
			PlanModifiers: []planmodifier.Int64{
				int64planmodifier.UseStateForUnknown(),
			},
		},
		"name": schema.StringAttribute{
			MarkdownDescription: "Name of the Elastic Fleet",
			Required:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
			},
		},
		"cluster_id": schema.Int64Attribute{
			MarkdownDescription: "ID of the associated cluster",
			Required:            true,
			PlanModifiers: []planmodifier.Int64{
				int64planmodifier.RequiresReplace(),
			},
		},
		"status": schema.StringAttribute{
			MarkdownDescription: "Status of the Elastic Fleet",
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.UseStateForUnknown(),
			},
		},
	}
}

func (r *ElasticFleetResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: elasticFleetDesc,
		Attributes:          elasticFleetResourceAttributes(),
	}
}

func (r *ElasticFleetResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *ElasticFleetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ElasticFleetResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	input := &client.ElasticFleetCreateInput{
		Name:      data.Name.ValueString(),
		ClusterID: data.ClusterID.ValueInt64(),
	}

	result, err := r.client.ElasticFleet().Create(ctx, input)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create elastic fleet, got error: %s", err))
		return
	}

	// Saved before waiting, so a fleet whose creation fails or is interrupted stays in the state, tainted.
	data.ID = types.Int64Value(result.ElasticFleet.ID)
	data.Status = types.StringValue(result.ElasticFleet.Status)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if result.Operation != nil {
		_, err = r.client.Operation().PollUntilDone(ctx, result.Operation.ID)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create elastic fleet, got error: %s", err))
			return
		}

		getResult, err := r.client.ElasticFleet().Get(ctx, result.ElasticFleet.ID)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read elastic fleet, got error: %s", err))
			return
		}
		data.Status = types.StringValue(getResult.ElasticFleet.Status)
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

func (r *ElasticFleetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ElasticFleetResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	result, err := r.client.ElasticFleet().Get(ctx, data.ID.ValueInt64())
	if err != nil {
		if err.HTTPStatusCode == 404 {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read elastic fleet, got error: %s", err))
		return
	}

	data.Name = types.StringValue(result.ElasticFleet.Name)
	data.ClusterID = types.Int64Value(result.ElasticFleet.ClusterID)
	data.Status = types.StringValue(result.ElasticFleet.Status)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ElasticFleetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// All attributes are RequiresReplace; no in-place update.
}

func (r *ElasticFleetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ElasticFleetResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	result, err := r.client.ElasticFleet().Delete(ctx, data.ID.ValueInt64())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete elastic fleet, got error: %s", err))
		return
	}

	if result.Operation != nil {
		_, err = r.client.Operation().PollUntilDone(ctx, result.Operation.ID)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete elastic fleet, got error: %s", err))
			return
		}
	}
}

var elasticFleetImportIDPattern = regexp.MustCompile(`elastic_fleets/(\d+)`)

func (r *ElasticFleetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	match := elasticFleetImportIDPattern.FindStringSubmatch(req.ID)
	if len(match) != 2 {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("ID does not follow format: %s", elasticFleetImportIDPattern.String()))
		return
	}

	id, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Invalid ID: %s", err))
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
