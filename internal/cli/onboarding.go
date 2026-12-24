package cli

import (
	"context"
	"flag"
	"fmt"
	"slices"
	"strconv"
)

const onboardingUsage = "usage: wmi onboarding status [--json] | reset [--user ID | --everyone]"

// onboarding shows how far the signed-in person is and starts onboarding
// again: their own, or as an administrator another person's or everyone's
// (docs/ONBOARDING.md).
func (c *CLI) onboarding(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("onboarding", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	user := fs.String("user", "", "reset this person's onboarding (id)")
	everyone := fs.Bool("everyone", false, "reset everyone's onboarding")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 || (*user != "" && *everyone) {
		return usageError(onboardingUsage)
	}
	switch rest[0] {
	case "status":
		if *user != "" || *everyone {
			return usageError(onboardingUsage)
		}
		var s struct {
			Enabled   bool `json:"enabled"`
			Checklist struct {
				Items []struct {
					Key   string `json:"key"`
					State string `json:"state"`
				} `json:"items"`
				Finished  int  `json:"finished"`
				Total     int  `json:"total"`
				Dismissed bool `json:"dismissed"`
			} `json:"checklist"`
			Tours map[string]struct {
				Version int    `json:"version"`
				Outcome string `json:"outcome"`
			} `json:"tours"`
		}
		if err := c.api(ctx, "GET", "/api/me/onboarding", nil, &s); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(s)
		}
		if !s.Enabled {
			fmt.Fprintln(c.Stdout, "The welcome page is turned off here.")
		}
		rows := [][]string{}
		for _, it := range s.Checklist.Items {
			rows = append(rows, []string{it.Key, it.State})
		}
		if len(rows) > 0 {
			c.table("CHECKLIST ITEM\tSTATE", rows)
		}
		fmt.Fprintf(c.Stdout, "%d of %d finished.\n", s.Checklist.Finished, s.Checklist.Total)
		names := []string{}
		for id := range s.Tours {
			names = append(names, id)
		}
		slices.Sort(names)
		rows = rows[:0]
		for _, id := range names {
			rows = append(rows, []string{id, strconv.Itoa(s.Tours[id].Version), s.Tours[id].Outcome})
		}
		if len(rows) > 0 {
			c.table("TOUR\tVERSION\tOUTCOME", rows)
		}
		return nil
	case "reset":
		if *user == "" && !*everyone {
			if err := c.api(ctx, "DELETE", "/api/me/onboarding", nil, nil); err != nil {
				return err
			}
			fmt.Fprintln(c.Stdout, "Your onboarding starts again at your next sign-in.")
			return nil
		}
		body := map[string]string{"scope": "everyone"}
		if *user != "" {
			body = map[string]string{"scope": "user", "userId": *user}
		}
		var out struct {
			People int `json:"people"`
		}
		if err := c.api(ctx, "POST", "/api/onboarding/reset", body, &out); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Onboarding starts again for %d account(s).\n", out.People)
		return nil
	}
	return usageError(onboardingUsage)
}
