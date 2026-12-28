package provider

import (
	"context"
	"fmt"
	"terraform-provider-meltcloud/internal/client"
	"terraform-provider-meltcloud/internal/kubernetes"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Ensure provider defined types fully satisfy framework interfaces.
var _ datasource.DataSource = &ClusterDataSource{}

func NewClusterDataSource() datasource.DataSource {
	return &ClusterDataSource{}
}

// ClusterDataSource defines the data source implementation.
type ClusterDataSource struct {
	client *client.Client
}

type ClusterDataSourceModel struct {
	ID                 types.Int64                `tfsdk:"id"`
	Name               types.String               `tfsdk:"name"`
	Version            types.String               `tfsdk:"version"`
	ControlPlaneStatus types.String               `tfsdk:"control_plane_status"`
	PatchVersion       types.String               `tfsdk:"patch_version"`
	ReleaseChannel     types.String               `tfsdk:"release_channel"`
	ManualVersion      types.String               `tfsdk:"manual_version"`
	KubernetesBundle   types.String               `tfsdk:"kubernetes_bundle"`
	PodCIDR            types.String               `tfsdk:"pod_cidr"`
	ServiceCIDR        types.String               `tfsdk:"service_cidr"`
	DNSServiceIP       types.String               `tfsdk:"dns_service_ip"`
	AddonKubeProxy     types.Bool                 `tfsdk:"addon_kube_proxy"`
	AddonCoreDNS       types.Bool                 `tfsdk:"addon_core_dns"`
	HighAvailability   types.Bool                 `tfsdk:"high_availability"`
	KubeConfigRaw      types.String               `tfsdk:"kubeconfig_raw"`
	KubeConfig         *KubeConfigDataSourceModel `tfsdk:"kubeconfig"`
	KubeConfigUserRaw  types.String               `tfsdk:"kubeconfig_user_raw"`
}

type KubeConfigDataSourceModel struct {
	Host                 types.String `tfsdk:"host"`
	Username             types.String `tfsdk:"username"`
	Password             types.String `tfsdk:"password"`
	ClientCertificate    types.String `tfsdk:"client_certificate"`
	ClientKey            types.String `tfsdk:"client_key"`
	ClusterCACertificate types.String `tfsdk:"cluster_ca_certificate"`
}

func (d *ClusterDataSource) Metadata(ctx context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cluster"
}

func (d *ClusterDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: clusterDesc,

		Attributes: withLookupAttributes(map[string]schema.Attribute{
			"control_plane_status": schema.StringAttribute{
				MarkdownDescription: rolloutStatusDesc("cluster control plane", clusterFailedStatuses),
				Computed:            true,
			},
			"version": schema.StringAttribute{
				MarkdownDescription: clusterResourceAttributes()["version"].GetMarkdownDescription(),
				Computed:            true,
			},
			"patch_version": schema.StringAttribute{
				MarkdownDescription: clusterResourceAttributes()["patch_version"].GetMarkdownDescription(),
				Computed:            true,
			},
			"release_channel": schema.StringAttribute{
				MarkdownDescription: clusterResourceAttributes()["release_channel"].GetMarkdownDescription(),
				Computed:            true,
			},
			"manual_version": schema.StringAttribute{
				MarkdownDescription: clusterResourceAttributes()["manual_version"].GetMarkdownDescription(),
				Computed:            true,
			},
			"kubernetes_bundle": schema.StringAttribute{
				MarkdownDescription: clusterResourceAttributes()["kubernetes_bundle"].GetMarkdownDescription(),
				Computed:            true,
			},
			"pod_cidr": schema.StringAttribute{
				MarkdownDescription: clusterResourceAttributes()["pod_cidr"].GetMarkdownDescription(),
				Computed:            true,
			},
			"service_cidr": schema.StringAttribute{
				MarkdownDescription: clusterResourceAttributes()["service_cidr"].GetMarkdownDescription(),
				Computed:            true,
			},
			"dns_service_ip": schema.StringAttribute{
				MarkdownDescription: clusterResourceAttributes()["dns_service_ip"].GetMarkdownDescription(),
				Computed:            true,
			},
			"addon_kube_proxy": schema.BoolAttribute{
				MarkdownDescription: "Whether the kube-proxy Addon is enabled",
				Computed:            true,
			},
			"addon_core_dns": schema.BoolAttribute{
				MarkdownDescription: "Whether the CoreDNS Addon is enabled",
				Computed:            true,
			},
			"high_availability": schema.BoolAttribute{
				MarkdownDescription: clusterResourceAttributes()["high_availability"].GetMarkdownDescription(),
				Computed:            true,
			},
			"kubeconfig": schema.SingleNestedAttribute{
				MarkdownDescription: clusterResourceAttributes()["kubeconfig"].GetMarkdownDescription(),
				Attributes: map[string]schema.Attribute{
					"host": schema.StringAttribute{
						Computed:  true,
						Sensitive: true,
					},
					"username": schema.StringAttribute{
						Computed:  true,
						Sensitive: true,
					},
					"password": schema.StringAttribute{
						Computed:  true,
						Sensitive: true,
					},
					"client_certificate": schema.StringAttribute{
						Computed:  true,
						Sensitive: true,
					},
					"client_key": schema.StringAttribute{
						Computed:  true,
						Sensitive: true,
					},
					"cluster_ca_certificate": schema.StringAttribute{
						Computed:  true,
						Sensitive: true,
					},
				},
				Computed:  true,
				Sensitive: true,
			},
			"kubeconfig_raw": schema.StringAttribute{
				MarkdownDescription: clusterResourceAttributes()["kubeconfig_raw"].GetMarkdownDescription(),
				Computed:            true,
				Sensitive:           true,
			},
			"kubeconfig_user_raw": schema.StringAttribute{
				MarkdownDescription: clusterResourceAttributes()["kubeconfig_user_raw"].GetMarkdownDescription(),
				Computed:            true,
				Sensitive:           true,
			},
		}, clusterResourceAttributes()["id"].GetMarkdownDescription(), clusterResourceAttributes()["name"].GetMarkdownDescription()),
	}
}

func (d *ClusterDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *ClusterDataSource) readCluster(ctx context.Context, data ClusterDataSourceModel) (*client.ClusterResult, *client.Error) {
	if data.ID.IsNull() {
		return d.client.Cluster().GetByName(ctx, data.Name.ValueString())
	}
	return d.client.Cluster().Get(ctx, data.ID.ValueInt64())
}

func (d *ClusterDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data ClusterDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	result, err := d.readCluster(ctx, data)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read cluster, got error: %s", err))
		return
	}
	cluster := result.Cluster

	data.ID = types.Int64Value(cluster.ID)
	data.Name = types.StringValue(cluster.Name)
	data.Version = types.StringValue(cluster.UserVersion)
	data.ControlPlaneStatus = types.StringValue(cluster.ControlPlaneStatus)
	data.PatchVersion = types.StringValue(cluster.PatchVersion)
	data.ReleaseChannel = types.StringValue(cluster.ReleaseChannel)
	data.ManualVersion = types.StringPointerValue(cluster.ManualVersion)
	data.KubernetesBundle = types.StringValue(cluster.KubernetesBundle)
	data.PodCIDR = types.StringValue(cluster.PodCIDR)
	data.ServiceCIDR = types.StringValue(cluster.ServiceCIDR)
	data.DNSServiceIP = types.StringValue(cluster.DNSServiceIP)
	data.AddonKubeProxy = types.BoolValue(cluster.AddonKubeProxy)
	data.AddonCoreDNS = types.BoolValue(cluster.AddonCoreDNS)
	data.HighAvailability = types.BoolValue(cluster.HighAvailability)
	data.KubeConfigRaw = types.StringValue(cluster.KubeConfig)
	data.KubeConfigUserRaw = types.StringValue(cluster.KubeConfigUser)

	kubeConfigDataModel, kErr := d.getKubeConfigResourceModel(cluster.KubeConfig)
	if kErr != nil {
		resp.Diagnostics.AddError("Client Error", kErr.Error())
		return
	}

	data.KubeConfig = kubeConfigDataModel
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (d *ClusterDataSource) getKubeConfigResourceModel(kubeconfig string) (*KubeConfigDataSourceModel, error) {
	kubeConfig, err := kubernetes.ParseKubeConfig(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("failed to parse kubeconfig: %w", err)
	}
	// Empty until the control plane is up.
	if len(kubeConfig.Clusters) == 0 || len(kubeConfig.Users) == 0 {
		return nil, nil
	}

	return &KubeConfigDataSourceModel{
		Host:                 types.StringValue(kubeConfig.Clusters[0].Cluster.Server),
		Username:             types.StringValue(kubeConfig.Users[0].Name),
		Password:             types.StringValue(""),
		ClientCertificate:    types.StringValue(kubeConfig.Users[0].User.ClientCertificateData),
		ClientKey:            types.StringValue(kubeConfig.Users[0].User.ClientKeyData),
		ClusterCACertificate: types.StringValue(kubeConfig.Clusters[0].Cluster.ClusterAuthorityData),
	}, nil
}
