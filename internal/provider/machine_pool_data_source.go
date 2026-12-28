package provider

import (
	"context"
	"fmt"
	"terraform-provider-meltcloud/internal/client"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ datasource.DataSource = &MachinePoolDataSource{}

func NewMachinePoolDataSource() datasource.DataSource {
	return &MachinePoolDataSource{}
}

// MachinePoolDataSource defines the data source implementation.
type MachinePoolDataSource struct {
	client *client.Client
}

// MachinePoolDataSourceModel describes the data source data model.
type MachinePoolDataSourceModel struct {
	ID               types.Int64  `tfsdk:"id"`
	ClusterID        types.Int64  `tfsdk:"cluster_id"`
	Name             types.String `tfsdk:"name"`
	Version          types.String `tfsdk:"version"`
	PatchVersion     types.String `tfsdk:"patch_version"`
	ReleaseChannel   types.String `tfsdk:"release_channel"`
	ManualVersion    types.String `tfsdk:"manual_version"`
	KubernetesBundle types.String `tfsdk:"kubernetes_bundle"`
	Status           types.String `tfsdk:"status"`
}

func (d *MachinePoolDataSource) Metadata(ctx context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_machine_pool"
}

func (d *MachinePoolDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: machinePoolDesc,

		Attributes: withLookupAttributes(map[string]schema.Attribute{
			"cluster_id": schema.Int64Attribute{
				MarkdownDescription: machinePoolResourceAttributes()["cluster_id"].GetMarkdownDescription(),
				Required:            true,
			},
			"version": schema.StringAttribute{
				MarkdownDescription: machinePoolResourceAttributes()["version"].GetMarkdownDescription(),
				Computed:            true,
			},
			"patch_version": schema.StringAttribute{
				MarkdownDescription: machinePoolResourceAttributes()["patch_version"].GetMarkdownDescription(),
				Computed:            true,
			},
			"release_channel": schema.StringAttribute{
				MarkdownDescription: machinePoolResourceAttributes()["release_channel"].GetMarkdownDescription(),
				Computed:            true,
			},
			"manual_version": schema.StringAttribute{
				MarkdownDescription: machinePoolResourceAttributes()["manual_version"].GetMarkdownDescription(),
				Computed:            true,
			},
			"kubernetes_bundle": schema.StringAttribute{
				MarkdownDescription: machinePoolResourceAttributes()["kubernetes_bundle"].GetMarkdownDescription(),
				Computed:            true,
			},
			"status": schema.StringAttribute{
				MarkdownDescription: rolloutStatusDesc("Machine Pool", machinePoolFailedStatuses),
				Computed:            true,
			},
		}, machinePoolResourceAttributes()["id"].GetMarkdownDescription(), machinePoolResourceAttributes()["name"].GetMarkdownDescription()),
	}
}

func (d *MachinePoolDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

	d.client = client
}

func (d *MachinePoolDataSource) readMachinePool(ctx context.Context, data MachinePoolDataSourceModel) (*client.MachinePoolResult, *client.Error) {
	if data.ID.IsNull() {
		return d.client.MachinePool().GetByName(ctx, data.ClusterID.ValueInt64(), data.Name.ValueString())
	}
	return d.client.MachinePool().Get(ctx, data.ClusterID.ValueInt64(), data.ID.ValueInt64())
}

func (d *MachinePoolDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data MachinePoolDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	result, err := d.readMachinePool(ctx, data)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read machine pool on cluster ID %d, got error: %s", data.ClusterID.ValueInt64(), err))
		return
	}

	data.ID = types.Int64Value(result.MachinePool.ID)
	data.Name = types.StringValue(result.MachinePool.Name)
	data.Version = types.StringValue(result.MachinePool.UserVersion)
	data.PatchVersion = types.StringValue(result.MachinePool.PatchVersion)
	data.ReleaseChannel = types.StringValue(result.MachinePool.ReleaseChannel)
	data.ManualVersion = types.StringPointerValue(result.MachinePool.ManualVersion)
	data.KubernetesBundle = types.StringValue(result.MachinePool.KubernetesBundle)
	data.Status = types.StringValue(result.MachinePool.Status)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
