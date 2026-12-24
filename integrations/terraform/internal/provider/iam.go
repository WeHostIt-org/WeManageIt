package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Groups and roles are data sources only: Core changes them in a browser
// session with a recent sign-in, never with an API key.

type iamDataSource struct {
	client      *client
	name        string
	path        string
	description string
}

func newGroupsDataSource() datasource.DataSource {
	return &iamDataSource{name: "groups", path: "/api/iam/groups", description: "Every group, to look IDs up by name. Groups are changed in WeManageIt only."}
}

func newRolesDataSource() datasource.DataSource {
	return &iamDataSource{name: "roles", path: "/api/iam/roles", description: "Every role template, to look IDs up by name. Roles are changed in WeManageIt only."}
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
