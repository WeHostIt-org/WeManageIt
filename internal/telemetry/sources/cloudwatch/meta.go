package cloudwatch

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"wemanageit/internal/telemetry/sources"
)

// Namespaces are common AWS namespaces, offered before any is listed.
var Namespaces = []string{
	"AWS/ApiGateway", "AWS/ApplicationELB", "AWS/AppSync", "AWS/AutoScaling", "AWS/Billing",
	"AWS/CloudFront", "AWS/DocDB", "AWS/DynamoDB", "AWS/EBS", "AWS/EC2", "AWS/ECS", "AWS/EFS",
	"AWS/EKS", "AWS/ElastiCache", "AWS/ELB", "AWS/ES", "AWS/Events", "AWS/Firehose", "AWS/Kafka",
	"AWS/Kinesis", "AWS/KMS", "AWS/Lambda", "AWS/Logs", "AWS/NATGateway", "AWS/NetworkELB",
	"AWS/RDS", "AWS/Redshift", "AWS/Route53", "AWS/S3", "AWS/SES", "AWS/SNS", "AWS/SQS",
	"AWS/States", "AWS/TransitGateway", "AWS/VPN", "AWS/WAFV2", "CWAgent",
}

type listMetricsRequest struct {
	Namespace  string      `json:"Namespace,omitempty"`
	MetricName string      `json:"MetricName,omitempty"`
	Dimensions []dimension `json:"Dimensions,omitempty"`
	NextToken  string      `json:"NextToken,omitempty"`
}

type listMetricsResponse struct {
	Metrics   []metric `json:"Metrics"`
	NextToken string   `json:"NextToken"`
}

// listMetrics pages through ListMetrics, up to maxPages.
func (s *Source) listMetrics(ctx context.Context, in listMetricsRequest) ([]metric, error) {
	var out []metric
	for page := 0; page < maxPages; page++ {
		var res listMetricsResponse
		if err := s.call(ctx, "monitoring", metricsTarget+"ListMetrics", metricsContentType, in, &res); err != nil {
			return nil, err
		}
		out = append(out, res.Metrics...)
		if res.NextToken == "" {
			break
		}
		in.NextToken = res.NextToken
	}
	return out, nil
}

// Metadata answers the query editor: namespaces, metrics (of
// params.namespace), dimensions (keys, of namespace and metricName),
// dimensionValues (of the dimension named by Label) and logGroups (whose
// names start with the search text).
func (s *Source) Metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	out, err := s.metadata(ctx, req)
	if err != nil {
		return nil, s.redactor().Scrub(err)
	}
	return out, nil
}

func (s *Source) metadata(ctx context.Context, req sources.MetaRequest) ([]string, error) {
	ns := strings.TrimSpace(req.Params["namespace"])
	name := strings.TrimSpace(req.Params["metricName"])
	set := map[string]bool{}
	switch req.What {
	case "namespaces":
		for _, n := range Namespaces {
			set[n] = true
		}
		ms, err := s.listMetrics(ctx, listMetricsRequest{})
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			set[m.Namespace] = true
		}
	case "metrics":
		if ns == "" {
			return nil, fmt.Errorf("choose a namespace first")
		}
		ms, err := s.listMetrics(ctx, listMetricsRequest{Namespace: ns})
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			set[m.MetricName] = true
		}
	case "dimensions", "dimensionValues":
		if ns == "" {
			return nil, fmt.Errorf("choose a namespace first")
		}
		in := listMetricsRequest{Namespace: ns, MetricName: name}
		if req.What == "dimensionValues" {
			if req.Label == "" {
				return nil, fmt.Errorf("choose a dimension first")
			}
			in.Dimensions = []dimension{{Name: req.Label}}
		}
		ms, err := s.listMetrics(ctx, in)
		if err != nil {
			return nil, err
		}
		for _, m := range ms {
			for _, d := range m.Dimensions {
				if req.What == "dimensions" {
					set[d.Name] = true
				} else if d.Name == req.Label {
					set[d.Value] = true
				}
			}
		}
	case "logGroups":
		return s.logGroups(ctx, strings.TrimSpace(req.Search))
	default:
		return nil, fmt.Errorf("CloudWatch has no %q metadata", req.What)
	}
	search := strings.ToLower(strings.TrimSpace(req.Search))
	out := make([]string, 0, len(set))
	for v := range set {
		if v != "" && (search == "" || strings.Contains(strings.ToLower(v), search)) {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out, nil
}

// logGroups pages through DescribeLogGroups.
func (s *Source) logGroups(ctx context.Context, prefix string) ([]string, error) {
	type request struct {
		LogGroupNamePrefix string `json:"logGroupNamePrefix,omitempty"`
		Limit              int    `json:"limit"`
		NextToken          string `json:"nextToken,omitempty"`
	}
	in := request{LogGroupNamePrefix: prefix, Limit: 50}
	var out []string
	for page := 0; page < maxPages; page++ {
		var res struct {
			LogGroups []struct {
				LogGroupName string `json:"logGroupName"`
			} `json:"logGroups"`
			NextToken string `json:"nextToken"`
		}
		if err := s.call(ctx, "logs", logsTarget+"DescribeLogGroups", logsContentType, in, &res); err != nil {
			return nil, err
		}
		for _, g := range res.LogGroups {
			out = append(out, g.LogGroupName)
		}
		if res.NextToken == "" {
			break
		}
		in.NextToken = res.NextToken
	}
	return out, nil
}
