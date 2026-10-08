package provider

import (
	"context"
	"net/url"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type stack struct {
	ID            string `json:"id"`
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	Definition    string `json:"definition"`
	Version       int    `json:"version"`
}

func (c *client) stack(ctx context.Context, id string) (stack, error) {
	var list []stack
	if err := c.do(ctx, "GET", "/api/stacks", nil, &list); err != nil {
		return stack{}, err
	}
	for _, s := range list {
		if s.ID == id {
			return s, nil
		}
	}
	return stack{}, &apiError{404, "stack " + id + " not found"}
}

type stackResource struct{ client *client }

func newStackResource() resource.Resource { return &stackResource{} }

type stackModel struct {
	ID            types.String `tfsdk:"id"`
	EnvironmentID types.String `tfsdk:"environment_id"`
	Name          types.String `tfsdk:"name"`
	Definition    types.String `tfsdk:"definition"`
	Deploy        types.Bool   `tfsdk:"deploy"`
	Version       types.Int64  `tfsdk:"version"`
}

func (r *stackResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_stack"
}

func (r *stackResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A saved Compose stack. Deleting it forgets the definition; running services are left alone.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"environment_id": schema.StringAttribute{Required: true, Description: "The Docker environment or server. Changing it replaces the stack.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"name": schema.StringAttribute{Required: true, Description: "The Compose project name (lowercase). Changing it replaces the stack.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"definition": schema.StringAttribute{Required: true, Description: "The Compose file."},
			"deploy": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				Description: "Deploy after each create or change and wait for it (up to 30 minutes). Otherwise the definition is only saved."},
			"version": schema.Int64Attribute{Computed: true, Description: "The saved definition's version."},
		},
	}
}

func (r *stackResource) Configure(_ context.Context, req resource.ConfigureRequest, _ *resource.ConfigureResponse) {
	if req.ProviderData != nil {
		r.client = req.ProviderData.(*client)
	}
}

// deploy queues a deploy and waits for it.
func (r *stackResource) deploy(ctx context.Context, id string) (string, error) {
	var j job
	if err := r.client.do(ctx, "POST", "/api/stacks/"+url.PathEscape(id)+"/deploy", nil, &j); err != nil {
		return "", err
	}
	done, err := r.client.wait(ctx, j.ID, 30*time.Minute)
	if err != nil {
		return "", err
	}
	if done.State != "succeeded" {
		return done.Output, &apiError{409, "the deploy " + done.State}
	}
	return "", nil
}

// saveError says what failed: saving, or the deploy after saving.
type saveError struct{ summary, detail string }

// save stores the definition and deploys it when asked. plan.ID is set once
// the stack is saved, even if the deploy then fails.
func (r *stackResource) save(ctx context.Context, plan *stackModel, method, path string, version int) *saveError {
	in := map[string]any{"environmentId": plan.EnvironmentID.ValueString(), "name": plan.Name.ValueString(), "definition": plan.Definition.ValueString(), "version": version}
	var saved struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	if err := r.client.do(ctx, method, path, in, &saved); err != nil {
		return &saveError{"Could not save the stack", err.Error()}
	}
	plan.ID, plan.Version = types.StringValue(saved.ID), types.Int64Value(int64(saved.Version))
	if plan.Deploy.ValueBool() {
		if output, err := r.deploy(ctx, saved.ID); err != nil {
			return &saveError{"The stack was saved but its deploy failed", err.Error() + "\n\n" + output}
		}
	}
	return nil
}

func (r *stackResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan stackModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if e := r.save(ctx, &plan, "POST", "/api/stacks", 0); e != nil {
		resp.Diagnostics.AddError(e.summary, e.detail)
	}
	if plan.ID.ValueString() != "" {
		// Keep a saved stack in state even when its deploy failed.
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
}

func (r *stackResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state stackModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.client.stack(ctx, state.ID.ValueString())
	if notFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Could not read the stack", err.Error())
		return
	}
	state.EnvironmentID, state.Name, state.Definition, state.Version = types.StringValue(s.EnvironmentID), types.StringValue(s.Name), types.StringValue(s.Definition), types.Int64Value(int64(s.Version))
	if state.Deploy.IsNull() {
		state.Deploy = types.BoolValue(false)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *stackResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state stackModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if e := r.save(ctx, &plan, "PUT", "/api/stacks/"+url.PathEscape(state.ID.ValueString()), int(state.Version.ValueInt64())); e != nil {
		resp.Diagnostics.AddError(e.summary, e.detail)
	}
	if plan.ID.ValueString() != "" {
		resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
	}
}

func (r *stackResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state stackModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if err := r.client.do(ctx, "DELETE", "/api/stacks/"+url.PathEscape(state.ID.ValueString()), nil, nil); err != nil && !notFound(err) {
		resp.Diagnostics.AddError("Could not delete the stack", err.Error())
	}
}

func (r *stackResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}
