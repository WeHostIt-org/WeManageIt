// Package provider implements the WeManageIt Terraform provider.
package provider

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

type wmiProvider struct{ version string }

// New returns the provider factory.
func New(version string) func() provider.Provider {
	return func() provider.Provider { return &wmiProvider{version: version} }
}

type providerModel struct {
	URL    types.String `tfsdk:"url"`
	APIKey types.String `tfsdk:"api_key"`
	CAFile types.String `tfsdk:"ca_file"`
}

func (p *wmiProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "wemanageit"
	resp.Version = p.version
}

func (p *wmiProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages WeManageIt through its API: servers' keys, stacks, Flows, alerting, uptime monitors, tenants and settings.",
		Attributes: map[string]schema.Attribute{
			"url":     schema.StringAttribute{Optional: true, Description: "Core's address, such as https://manage.example.org. Defaults to WMI_URL."},
			"api_key": schema.StringAttribute{Optional: true, Sensitive: true, Description: "An administrator's API key. Defaults to WMI_API_KEY."},
			"ca_file": schema.StringAttribute{Optional: true, Description: "PEM CA for Core's certificate. Defaults to WMI_CA_FILE."},
		},
	}
}

func (p *wmiProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	pick := func(v types.String, env string) string {
		if !v.IsNull() && !v.IsUnknown() && v.ValueString() != "" {
			return v.ValueString()
		}
		return os.Getenv(env)
	}
	address, key, caFile := pick(cfg.URL, "WMI_URL"), pick(cfg.APIKey, "WMI_API_KEY"), pick(cfg.CAFile, "WMI_CA_FILE")
	u, err := url.Parse(address)
	if address == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		resp.Diagnostics.AddError("WeManageIt address missing", "Set url in the provider block or WMI_URL to Core's http or https address.")
		return
	}
	if key == "" {
		resp.Diagnostics.AddError("WeManageIt API key missing", "Set api_key in the provider block or WMI_API_KEY to an administrator's API key.")
		return
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		pool := x509.NewCertPool()
		if err != nil || !pool.AppendCertsFromPEM(pem) {
			resp.Diagnostics.AddError("Invalid CA file", "ca_file must name a readable PEM certificate file.")
			return
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	c := &client{base: strings.TrimRight(address, "/"), key: key, http: &http.Client{Timeout: 60 * time.Second, Transport: transport}}
	resp.ResourceData = c
	resp.DataSourceData = c
}

func (p *wmiProvider) Resources(context.Context) []func() resource.Resource {
	return append([]func() resource.Resource{newEnvironmentResource, newStackResource}, genericResources()...)
}

func (p *wmiProvider) DataSources(context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{newEnvironmentsDataSource, newGroupsDataSource, newRolesDataSource, newAccountDataSource}
}
