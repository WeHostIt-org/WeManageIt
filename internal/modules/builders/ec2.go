package builders

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/awssig"
)

// ec2 calls the Amazon EC2 Query API with an access key.
type ec2 struct {
	client   *http.Client
	endpoint string
	region   string
	key      string
	secret   string
}

// awsError is an EC2 error response.
type awsError struct{ Code, Message string }

func (e *awsError) Error() string { return "AWS " + e.Code + ": " + e.Message }

func (c *ec2) call(ctx context.Context, action string, params url.Values, out any) error {
	params.Set("Action", action)
	params.Set("Version", "2016-11-15")
	body := []byte(params.Encode())
	req, err := http.NewRequestWithContext(ctx, "POST", c.endpoint, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	awssig.Sign(req, body, c.key, c.secret, c.region, "ec2", time.Now())
	res, err := c.client.Do(req)
	if err != nil {
		return fmt.Errorf("Cannot reach Amazon EC2: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		var e struct {
			Errors []awsError `xml:"Errors>Error"`
		}
		if xml.Unmarshal(raw, &e) == nil && len(e.Errors) > 0 {
			return &e.Errors[0]
		}
		return fmt.Errorf("Amazon EC2 answered %d", res.StatusCode)
	}
	if out != nil {
		return xml.Unmarshal(raw, out)
	}
	return nil
}

// launch is one RunInstances request.
type launch struct {
	AWS
	Token    string
	Name     string
	Builder  string
	UserData string
	Spot     bool
	DryRun   bool
}

func (c *ec2) run(ctx context.Context, l launch) (string, error) {
	p := url.Values{}
	p.Set("ImageId", l.ImageID)
	p.Set("InstanceType", l.InstanceType)
	p.Set("MinCount", "1")
	p.Set("MaxCount", "1")
	p.Set("ClientToken", l.Token)
	p.Set("InstanceInitiatedShutdownBehavior", "terminate")
	p.Set("UserData", base64.StdEncoding.EncodeToString([]byte(l.UserData)))
	if l.SubnetID != "" {
		p.Set("SubnetId", l.SubnetID)
	}
	for i, g := range l.SecurityGroupIDs {
		p.Set("SecurityGroupId."+strconv.Itoa(i+1), g)
	}
	if l.KeyName != "" {
		p.Set("KeyName", l.KeyName)
	}
	if l.InstanceProfile != "" {
		p.Set("IamInstanceProfile.Name", l.InstanceProfile)
	}
	for i, t := range [][2]string{{"Name", l.Name}, {"wemanageit:builder", l.Builder}, {"wemanageit:managed", "true"}} {
		p.Set("TagSpecification.1.ResourceType", "instance")
		p.Set(fmt.Sprintf("TagSpecification.1.Tag.%d.Key", i+1), t[0])
		p.Set(fmt.Sprintf("TagSpecification.1.Tag.%d.Value", i+1), t[1])
	}
	if l.Spot {
		p.Set("InstanceMarketOptions.MarketType", "spot")
		p.Set("InstanceMarketOptions.SpotOptions.SpotInstanceType", "one-time")
		p.Set("InstanceMarketOptions.SpotOptions.InstanceInterruptionBehavior", "terminate")
		if l.SpotMaxPrice != "" {
			p.Set("InstanceMarketOptions.SpotOptions.MaxPrice", l.SpotMaxPrice)
		}
	}
	if l.DryRun {
		p.Set("DryRun", "true")
	}
	var out struct {
		Instances []struct {
			ID string `xml:"instanceId"`
		} `xml:"instancesSet>item"`
	}
	if err := c.call(ctx, "RunInstances", p, &out); err != nil {
		return "", err
	}
	if len(out.Instances) == 0 || out.Instances[0].ID == "" {
		return "", errors.New("Amazon EC2 did not return an instance")
	}
	return out.Instances[0].ID, nil
}

func (c *ec2) terminate(ctx context.Context, id string) error {
	err := c.call(ctx, "TerminateInstances", url.Values{"InstanceId.1": {id}}, nil)
	var e *awsError
	// An instance that is already gone needs nothing more.
	if errors.As(err, &e) && e.Code == "InvalidInstanceID.NotFound" {
		return nil
	}
	return err
}

// capacity reports whether an error means Spot capacity or price was not
// available, so an on-demand instance may be tried instead.
func capacity(err error) bool {
	var e *awsError
	if !errors.As(err, &e) {
		return false
	}
	switch e.Code {
	case "InsufficientInstanceCapacity", "SpotMaxPriceTooLow", "MaxSpotInstanceCountExceeded", "InsufficientCapacity":
		return true
	}
	return false
}
