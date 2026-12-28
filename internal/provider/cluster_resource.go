package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"terraform-provider-meltcloud/internal/client"
	"terraform-provider-meltcloud/internal/kubernetes"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Ensure provider defined types fully satisfy framework interfaces.
var (
	_ resource.Resource                     = &ClusterResource{}
	_ resource.ResourceWithImportState      = &ClusterResource{}
	_ resource.ResourceWithConfigValidators = &ClusterResource{}
)

func NewClusterResource() resource.Resource {
	return &ClusterResource{}
}

// ClusterResource defines the resource implementation.
type ClusterResource struct {
	client *client.Client
}

// ClusterResourceModel describes the resource data model.
type ClusterResourceModel struct {
	ID                 types.Int64  `tfsdk:"id"`
	Name               types.String `tfsdk:"name"`
	ControlPlaneStatus types.String `tfsdk:"control_plane_status"`
	Version            types.String `tfsdk:"version"`
	PatchVersion       types.String `tfsdk:"patch_version"`
	ReleaseChannel     types.String `tfsdk:"release_channel"`
	ManualVersion      types.String `tfsdk:"manual_version"`
	KubernetesBundle   types.String `tfsdk:"kubernetes_bundle"`
	PodCIDR            types.String `tfsdk:"pod_cidr"`
	ServiceCIDR        types.String `tfsdk:"service_cidr"`
	DNSServiceIP       types.String `tfsdk:"dns_service_ip"`
	AddonKubeProxy     types.Bool   `tfsdk:"addon_kube_proxy"`
	AddonCoreDNS       types.Bool   `tfsdk:"addon_core_dns"`
	HighAvailability   types.Bool   `tfsdk:"high_availability"`
	KubeConfigRaw      types.String `tfsdk:"kubeconfig_raw"`
	KubeConfig         types.Object `tfsdk:"kubeconfig"`
	KubeConfigUserRaw  types.String `tfsdk:"kubeconfig_user_raw"`
}

type KubeConfigResourceModel struct {
	Host                 types.String `tfsdk:"host"`
	Username             types.String `tfsdk:"username"`
	Password             types.String `tfsdk:"password"`
	ClientCertificate    types.String `tfsdk:"client_certificate"`
	ClientKey            types.String `tfsdk:"client_key"`
	ClusterCACertificate types.String `tfsdk:"cluster_ca_certificate"`
}

func (r *ClusterResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_cluster"
}

const clusterDesc string = "A [Cluster](https://docs.meltcloud.io/tasks/clusters/create) in meltcloud consists of a **Kubernetes Control Plane** and associated objects like [Machine Pools](https://docs.meltcloud.io/tasks/machine-pools/create) (which hold assigned [Machines](https://docs.meltcloud.io/concepts/machines))."

func clusterResourceAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id": schema.Int64Attribute{
			Computed:            true,
			MarkdownDescription: "Internal ID of the Cluster in meltcloud",
			PlanModifiers: []planmodifier.Int64{
				int64planmodifier.UseStateForUnknown(),
			},
		},
		"name": schema.StringAttribute{
			MarkdownDescription: "Name of the cluster, not case-sensitive. Must be unique within the organization and consist of lower case alphanumeric characters, '-' or '.', and must start and end with an alphanumeric character (e.g. 'example.com')",
			Required:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
			},
		},
		"control_plane_status": schema.StringAttribute{
			MarkdownDescription: rolloutStatusDesc("cluster control plane", clusterFailedStatuses) +
				" The next apply rolls it out again.",
			Computed: true,
			PlanModifiers: []planmodifier.String{
				retryFailedRollout(clusterFailedStatuses),
			},
		},
		"version": versionAttribute("Kubernetes minor version of the cluster control plane"),
		"patch_version": schema.StringAttribute{
			MarkdownDescription: "Kubernetes patch version of the cluster control plane",
			Computed:            true,
		},
		"release_channel": releaseChannelAttribute("A new Cluster without a channel follows the installation's default channel. " +
			"Switching to another channel without changing `version` moves the Cluster to the newest " +
			"Kubernetes Bundle of that channel on its minor version."),
		"manual_version":    manualVersionAttribute(),
		"kubernetes_bundle": kubernetesBundleAttribute(),
		"pod_cidr": schema.StringAttribute{
			MarkdownDescription: "CIDR for the Kubernetes Pods. If not specified, a default will be assigned automatically.",
			Optional:            true,
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
				stringplanmodifier.UseStateForUnknown(),
			},
		},
		"service_cidr": schema.StringAttribute{
			MarkdownDescription: "CIDR for the Kubernetes Services. If not specified, a default will be assigned automatically.",
			Optional:            true,
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
				stringplanmodifier.UseStateForUnknown(),
			},
		},
		"dns_service_ip": schema.StringAttribute{
			MarkdownDescription: "IP for the DNS service. If not specified, it is derived from the service CIDR automatically.",
			Optional:            true,
			Computed:            true,
			PlanModifiers: []planmodifier.String{
				stringplanmodifier.RequiresReplace(),
				stringplanmodifier.UseStateForUnknown(),
			},
		},
		"addon_kube_proxy": schema.BoolAttribute{
			MarkdownDescription: "Enable the kube-proxy Addon. Changing it adds or removes the Addon in place, see [Configure Add-ons](https://docs.meltcloud.io/tasks/clusters/addons). Turning it off breaks Service routing unless the CNI replaces it, such as Cilium's kube-proxy replacement",
			Optional:            true,
			Computed:            true,
			Default:             booldefault.StaticBool(true),
		},
		"addon_core_dns": schema.BoolAttribute{
			MarkdownDescription: "Enable the CoreDNS Addon. Changing it adds or removes the Addon in place, see [Configure Add-ons](https://docs.meltcloud.io/tasks/clusters/addons). Turning it off breaks DNS unless another DNS server replaces it",
			Optional:            true,
			Computed:            true,
			Default:             booldefault.StaticBool(true),
		},
		"high_availability": schema.BoolAttribute{
			MarkdownDescription: "Runs the control plane with multiple replicas, see [Enable High Availability](https://docs.meltcloud.io/tasks/clusters/high-availability). Available once the Nest is [scaled out](https://docs.meltcloud.io/tasks/nest/scale-out). Changing it grows or shrinks the control plane in place, without replacing the Cluster",
			Optional:            true,
			Computed:            true,
			Default:             booldefault.StaticBool(false),
		},
		"kubeconfig": schema.SingleNestedAttribute{
			Description: "Kubeconfig values for the admin user",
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
			Description: "Kubeconfig file for the admin user",
			Computed:    true,
			Sensitive:   true,
		},
		"kubeconfig_user_raw": schema.StringAttribute{
			Description: "Kubeconfig file for the regular (OIDC) users",
			Computed:    true,
			Sensitive:   true,
		},
	}
}

func (r *ClusterResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: clusterDesc,

		Attributes: clusterResourceAttributes(),
	}
}

func (r *ClusterResource) ConfigValidators(ctx context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{releaseChannelValidator{}}
}

func (r *ClusterResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *ClusterResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ClusterResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	var addonKubeProxy *bool
	if !data.AddonKubeProxy.IsNull() && !data.AddonKubeProxy.IsUnknown() {
		addonKubeProxy = data.AddonKubeProxy.ValueBoolPointer()
	}

	var addonCoreDNS *bool
	if !data.AddonCoreDNS.IsNull() && !data.AddonCoreDNS.IsUnknown() {
		addonCoreDNS = data.AddonCoreDNS.ValueBoolPointer()
	}

	clusterCreateInput := &client.ClusterCreateInput{
		Name:             data.Name.ValueString(),
		UserVersion:      data.Version.ValueString(),
		ReleaseChannel:   data.ReleaseChannel.ValueString(),
		ManualVersion:    optionalString(data.ManualVersion),
		PodCIDR:          optionalString(data.PodCIDR),
		ServiceCIDR:      optionalString(data.ServiceCIDR),
		DNSServiceIP:     optionalString(data.DNSServiceIP),
		AddonKubeProxy:   addonKubeProxy,
		AddonCoreDNS:     addonCoreDNS,
		HighAvailability: data.HighAvailability.ValueBoolPointer(),
	}

	clusterCreateResult, err := r.client.Cluster().Create(ctx, clusterCreateInput)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to create cluster, got error: %s", err))
		return
	}

	// Saved before waiting, so a cluster whose creation fails or is interrupted stays in the state, tainted.
	data.ID = types.Int64Value(clusterCreateResult.Cluster.ID)
	resp.Diagnostics.Append(r.writeState(ctx, &resp.State, clusterCreateResult.Cluster, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if clusterCreateResult.Operation == nil {
		resp.Diagnostics.AddError("Server Error", "Created cluster, but did not get operation")
		return
	}

	_, err = r.client.Operation().PollUntilDone(ctx, clusterCreateResult.Operation.ID)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("error during creation of cluster, got error: %s", err))
		r.refreshState(ctx, &resp.State, &data)
		return
	}

	clusterGetResult, err := r.client.Cluster().Get(ctx, data.ID.ValueInt64())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read cluster, got error: %s", err))
		return
	}

	resp.Diagnostics.Append(r.writeState(ctx, &resp.State, clusterGetResult.Cluster, &data)...)
}

func (r *ClusterResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ClusterResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	result, err := r.client.Cluster().Get(ctx, data.ID.ValueInt64())
	if err != nil {
		if err.HTTPStatusCode == 404 {
			resp.State.RemoveResource(ctx)
			return
		}

		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read cluster, got error: %s", err))
		return
	}

	resp.Diagnostics.Append(r.writeState(ctx, &resp.State, result.Cluster, &data)...)
}

// writeState stores the cluster in data and the state, kubeconfig included.
func (r *ClusterResource) writeState(ctx context.Context, state *tfsdk.State, cluster *client.Cluster, data *ClusterResourceModel) diag.Diagnostics {
	var diags diag.Diagnostics

	r.setValues(cluster, data)
	diags.Append(state.Set(ctx, data)...)

	kubeConfigResourceModel, err := r.getKubeConfigResourceModel(cluster.KubeConfig)
	if err != nil {
		diags.AddError("Client Error", err.Error())
		return diags
	}

	diags.Append(state.SetAttribute(ctx, path.Root("kubeconfig"), kubeConfigResourceModel)...)
	return diags
}

// refreshState stores the cluster as it is after a failed operation, so the state shows the failed status.
// It keeps the state as it is if the cluster cannot be read, e.g. after the apply was interrupted.
func (r *ClusterResource) refreshState(ctx context.Context, state *tfsdk.State, data *ClusterResourceModel) {
	result, err := r.client.Cluster().Get(ctx, data.ID.ValueInt64())
	if err != nil {
		return
	}
	// Errors setting the state would only hide the error of the operation.
	_ = r.writeState(ctx, state, result.Cluster, data)
}

func (r *ClusterResource) setValues(result *client.Cluster, data *ClusterResourceModel) {
	data.Name = types.StringValue(result.Name)
	data.ControlPlaneStatus = types.StringValue(result.ControlPlaneStatus)
	data.Version = types.StringValue(result.UserVersion)
	data.PatchVersion = types.StringValue(result.PatchVersion)
	data.ReleaseChannel = types.StringValue(result.ReleaseChannel)
	data.ManualVersion = types.StringPointerValue(result.ManualVersion)
	data.KubernetesBundle = types.StringValue(result.KubernetesBundle)
	data.PodCIDR = types.StringValue(result.PodCIDR)
	data.ServiceCIDR = types.StringValue(result.ServiceCIDR)
	data.DNSServiceIP = types.StringValue(result.DNSServiceIP)
	data.AddonKubeProxy = types.BoolValue(result.AddonKubeProxy)
	data.AddonCoreDNS = types.BoolValue(result.AddonCoreDNS)
	data.HighAvailability = types.BoolValue(result.HighAvailability)
	data.KubeConfigRaw = types.StringValue(result.KubeConfig)
	data.KubeConfigUserRaw = types.StringValue(result.KubeConfigUser)
}

func (r *ClusterResource) getKubeConfigResourceModel(kubeconfig string) (*KubeConfigResourceModel, error) {
	kubeConfig, err := kubernetes.ParseKubeConfig(kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("failed to parse kubeconfig: %w", err)
	}
	// Empty until the control plane is up.
	if len(kubeConfig.Clusters) == 0 || len(kubeConfig.Users) == 0 {
		return nil, nil
	}

	return &KubeConfigResourceModel{
		Host:                 types.StringValue(kubeConfig.Clusters[0].Cluster.Server),
		Username:             types.StringValue(kubeConfig.Users[0].Name),
		Password:             types.StringValue(""),
		ClientCertificate:    types.StringValue(kubeConfig.Users[0].User.ClientCertificateData),
		ClientKey:            types.StringValue(kubeConfig.Users[0].User.ClientKeyData),
		ClusterCACertificate: types.StringValue(kubeConfig.Clusters[0].Cluster.ClusterAuthorityData),
	}, nil
}

func (r *ClusterResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data ClusterResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	clusterUpdateInput := &client.ClusterUpdateInput{
		UserVersion:      data.Version.ValueString(),
		ReleaseChannel:   data.ReleaseChannel.ValueString(),
		ManualVersion:    optionalString(data.ManualVersion),
		HighAvailability: data.HighAvailability.ValueBoolPointer(),
		AddonKubeProxy:   data.AddonKubeProxy.ValueBoolPointer(),
		AddonCoreDNS:     data.AddonCoreDNS.ValueBoolPointer(),
	}

	result, err := r.client.Cluster().Update(ctx, data.ID.ValueInt64(), clusterUpdateInput)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update cluster, got error: %s", err))
		return
	}

	if result.Operation != nil {
		_, err = r.client.Operation().PollUntilDone(ctx, result.Operation.ID)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to update cluster, got error: %s", err))
			r.refreshState(ctx, &resp.State, &data)
			return
		}

		result, err = r.client.Cluster().Get(ctx, data.ID.ValueInt64())
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to read cluster, got error: %s", err))
			return
		}
	}

	resp.Diagnostics.Append(r.writeState(ctx, &resp.State, result.Cluster, &data)...)

	if status := result.Cluster.ControlPlaneStatus; slices.Contains(clusterFailedStatuses, status) {
		resp.Diagnostics.AddError("Rollout Not Retried", rolloutNotRetriedError("Cluster", status, "Roll out the last revision again on the meltcloud console.",
			fmt.Sprintf("%s/ui/orgs/%s/clusters/%d/revisions", r.client.Endpoint, r.client.Organization, data.ID.ValueInt64())))
	}
}

func (r *ClusterResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ClusterResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	result, err := r.client.Cluster().Delete(ctx, data.ID.ValueInt64())
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete cluster, got error: %s", err))
		return
	}
	if result.Operation != nil {
		_, err = r.client.Operation().PollUntilDone(ctx, result.Operation.ID)
		if err != nil {
			resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Unable to delete cluster, got error: %s", err))
			return
		}
	}
}

var clusterImportIDPattern = regexp.MustCompile(`clusters/(\d+)`)

func (r *ClusterResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	match := clusterImportIDPattern.FindStringSubmatch(req.ID)
	if len(match) != 2 {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("ID does not follow format: %s", clusterImportIDPattern.String()))
		return
	}

	id, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Client Error", fmt.Sprintf("Invalid ID: %s", err))
		return
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)

	if resp.Diagnostics.HasError() {
		return
	}
}
