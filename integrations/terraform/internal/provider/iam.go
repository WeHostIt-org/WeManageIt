package provider

import (
	"context"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Data sources to look IDs up by name. Core answers them, as it does the
// resources for groups and roles, only for the key of a service account
// that manages access.

type iamDataSource struct {
	client      *client
	name        string
	path        string
	description string
}

func newGroupsDataSource() datasource.DataSource {
	return &iamDataSource{name: "groups", path: "/api/iam/groups", description: "Every group, to look IDs up by name."}
}

func newRolesDataSource() datasource.DataSource {
	return &iamDataSource{name: "roles", path: "/api/iam/roles", description: "Every role template, to look IDs up by name."}
}

type iamItem struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
}

func (d *iamDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + d.name
}

func (d *iamDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{Description: d.description, Attributes: map[string]schema.Attribute{
		"items": schema.ListNestedAttribute{Computed: true, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Computed: true},
			"name":        schema.StringAttribute{Computed: true},
			"description": schema.StringAttribute{Computed: true},
		}}},
	}}
}

func (d *iamDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	if req.ProviderData != nil {
		d.client = req.ProviderData.(*client)
	}
}

func (d *iamDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	var list []struct{ ID, Name, Description string }
	if err := d.client.do(ctx, "GET", d.path, nil, &list); err != nil {
		resp.Diagnostics.AddError("Could not list the "+d.name, err.Error())
		return
	}
	out := struct {
		Items []iamItem `tfsdk:"items"`
	}{Items: []iamItem{}}
	for _, x := range list {
		out.Items = append(out.Items, iamItem{types.StringValue(x.ID), types.StringValue(x.Name), types.StringValue(x.Description)})
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}

// accountDataSource finds one person or service account by name.
type accountDataSource struct{ client *client }

func newAccountDataSource() datasource.DataSource { return &accountDataSource{} }

func (d *accountDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_account"
}

func (d *accountDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{Description: "A person or service account, by its exact name in any letter case.", Attributes: map[string]schema.Attribute{
		"name":      schema.StringAttribute{Required: true, Description: "The username, or the service account's name."},
		"id":        schema.StringAttribute{Computed: true},
		"kind":      schema.StringAttribute{Computed: true, Description: "person or service."},
		"principal": schema.StringAttribute{Computed: true, Description: "user:<ID>, as permissions and role assignments name it."},
	}}
}

func (d *accountDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, _ *datasource.ConfigureResponse) {
	if req.ProviderData != nil {
		d.client = req.ProviderData.(*client)
	}
}

func (d *accountDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var it struct {
		Name      types.String `tfsdk:"name"`
		ID        types.String `tfsdk:"id"`
		Kind      types.String `tfsdk:"kind"`
		Principal types.String `tfsdk:"principal"`
	}
	if resp.Diagnostics.Append(req.Config.Get(ctx, &it)...); resp.Diagnostics.HasError() {
		return
	}
	var found struct{ ID, Kind, Principal string }
	if err := d.client.do(ctx, "GET", "/api/iam/principals?name="+url.QueryEscape(it.Name.ValueString()), nil, &found); err != nil {
		resp.Diagnostics.AddError("Could not find "+it.Name.ValueString(), err.Error())
		return
	}
	it.ID, it.Kind, it.Principal = types.StringValue(found.ID), types.StringValue(found.Kind), types.StringValue(found.Principal)
	resp.Diagnostics.Append(resp.State.Set(ctx, it)...)
}
