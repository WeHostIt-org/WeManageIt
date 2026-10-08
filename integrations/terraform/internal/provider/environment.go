package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	dschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// environment is the API's view of an environment.
type environment struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Endpoint string   `json:"endpoint"`
	Tags     []string `json:"tags"`
	HasTLS   bool     `json:"hasTLS"`
	Kind     string   `json:"kind"`
}

func (c *client) environment(ctx context.Context, id string) (environment, error) {
	var list []environment
	if err := c.do(ctx, "GET", "/api/environments", nil, &list); err != nil {
		return environment{}, err
	}
	for _, e := range list {
		if e.ID == id {
			return e, nil
		}
	}
	return environment{}, &apiError{404, "environment " + id + " not found"}
}

type environmentResource struct{ client *client }

func newEnvironmentResource() resource.Resource { return &environmentResource{} }

type environmentModel struct {
	ID             types.String `tfsdk:"id"`
	Name           types.String `tfsdk:"name"`
	Endpoint       types.String `tfsdk:"endpoint"`
	Kind           types.String `tfsdk:"kind"`
	Tags           types.List   `tfsdk:"tags"`
	TLSCA          types.String `tfsdk:"tls_ca"`
	TLSCertificate types.String `tfsdk:"tls_certificate"`
	TLSKey         types.String `tfsdk:"tls_key"`
	TLSToken       types.String `tfsdk:"tls_token"`
	HasTLS         types.Bool   `tfsdk:"has_tls"`
}

func (r *environmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_environment"
}

func (r *environmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A Docker engine or Kubernetes cluster connected directly to WeManageIt. Agent-managed servers enroll themselves and are not managed here.",
		Attributes: map[string]schema.Attribute{
			"id":       schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"name":     schema.StringAttribute{Required: true, Description: "Unique environment name."},
			"endpoint": schema.StringAttribute{Required: true, Description: "unix:///var/run/docker.sock, an https:// Docker endpoint, or a Kubernetes API address."},
			"kind": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("docker"),
				Description: "docker or kubernetes. Changing it replaces the environment.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"tags": schema.ListAttribute{ElementType: types.StringType, Optional: true, Computed: true,
				Default: listdefault.StaticValue(types.ListValueMust(types.StringType, []attr.Value{})), Description: "Up to 20 tags."},
			"tls_ca":          schema.StringAttribute{Optional: true, Sensitive: true, Description: "PEM CA. Credentials are write-only: WeManageIt never returns them."},
			"tls_certificate": schema.StringAttribute{Optional: true, Sensitive: true, Description: "PEM client certificate."},
			"tls_key":         schema.StringAttribute{Optional: true, Sensitive: true, Description: "PEM client private key."},
			"tls_token":       schema.StringAttribute{Optional: true, Sensitive: true, Description: "Kubernetes bearer token."},
			"has_tls":         schema.BoolAttribute{Computed: true, Description: "Whether WeManageIt holds credentials for this environment."},
		},
	}
}

func (r *environmentResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData != nil {
		r.client = req.ProviderData.(*client)
	}
}

func (m environmentModel) input(ctx context.Context) (map[string]any, error) {
	tags := []string{}
	if !m.Tags.IsNull() && !m.Tags.IsUnknown() {
		if diags := m.Tags.ElementsAs(ctx, &tags, false); diags.HasError() {
			return nil, fmt.Errorf("invalid tags")
		}
	}
	in := map[string]any{"name": m.Name.ValueString(), "endpoint": m.Endpoint.ValueString(), "kind": m.Kind.ValueString(), "tags": tags}
	tls := map[string]string{}
	for key, v := range map[string]types.String{"ca": m.TLSCA, "certificate": m.TLSCertificate, "key": m.TLSKey, "token": m.TLSToken} {
		if !v.IsNull() && v.ValueString() != "" {
			tls[key] = v.ValueString()
		}
	}
	if len(tls) > 0 {
		in["tls"] = tls
	}
	return in, nil
}

func (m *environmentModel) apply(e environment) {
	m.ID, m.Name, m.Endpoint, m.Kind = types.StringValue(e.ID), types.StringValue(e.Name), types.StringValue(e.Endpoint), types.StringValue(e.Kind)
	tags := make([]attr.Value, len(e.Tags))
	for i, t := range e.Tags {
		tags[i] = types.StringValue(t)
	}
	m.Tags = types.ListValueMust(types.StringType, tags)
	m.HasTLS = types.BoolValue(e.HasTLS)
}

func (r *environmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan environmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in, err := plan.input(ctx)
	var saved environment
	if err == nil {
		err = r.client.do(ctx, "POST", "/api/environments", in, &saved)
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not create the environment", err.Error())
		return
	}
	plan.apply(saved)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *environmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state environmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	e, err := r.client.environment(ctx, state.ID.ValueString())
	if notFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read the environment", err.Error())
		return
	}
	state.apply(e)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *environmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state environmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	in, err := plan.input(ctx)
	var saved environment
	if err == nil {
		err = r.client.do(ctx, "PUT", "/api/environments/"+url.PathEscape(state.ID.ValueString()), in, &saved)
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not update the environment", err.Error())
		return
	}
	plan.apply(saved)
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *environmentResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state environmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if err := r.client.do(ctx, "DELETE", "/api/environments/"+url.PathEscape(state.ID.ValueString()), nil, nil); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Could not delete the environment", err.Error())
	}
}

func (r *environmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// environmentsDataSource lists every environment, including servers.
type environmentsDataSource struct{ client *client }

func newEnvironmentsDataSource() datasource.DataSource { return &environmentsDataSource{} }

type environmentsModel struct {
	Environments []environmentItem `tfsdk:"environments"`
}

type environmentItem struct {
	ID       types.String `tfsdk:"id"`
	Name     types.String `tfsdk:"name"`
	Endpoint types.String `tfsdk:"endpoint"`
	Kind     types.String `tfsdk:"kind"`
	Tags     types.List   `tfsdk:"tags"`
}

func (d *environmentsDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_environments"
}

func (d *environmentsDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = dschema.Schema{
		Description: "Every environment and server, to look IDs up by name or tag.",
		Attributes: map[string]dschema.Attribute{
			"environments": dschema.ListNestedAttribute{Computed: true, NestedObject: dschema.NestedAttributeObject{Attributes: map[string]dschema.Attribute{
				"id":       dschema.StringAttribute{Computed: true},
				"name":     dschema.StringAttribute{Computed: true},
				"endpoint": dschema.StringAttribute{Computed: true},
				"kind":     dschema.StringAttribute{Computed: true},
				"tags":     dschema.ListAttribute{Computed: true, ElementType: types.StringType},
			}}},
		},
	}
}

func (d *environmentsDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	if req.ProviderData != nil {
		d.client = req.ProviderData.(*client)
	}
}

func (d *environmentsDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	var list []environment
	if err := d.client.do(ctx, "GET", "/api/environments", nil, &list); err != nil {
		resp.Diagnostics.AddError("Could not list environments", err.Error())
		return
	}
	out := environmentsModel{Environments: []environmentItem{}}
	for _, e := range list {
		tags := make([]attr.Value, len(e.Tags))
		for i, t := range e.Tags {
			tags[i] = types.StringValue(t)
		}
		out.Environments = append(out.Environments, environmentItem{types.StringValue(e.ID), types.StringValue(e.Name), types.StringValue(e.Endpoint), types.StringValue(e.Kind), types.ListValueMust(types.StringType, tags)})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}
