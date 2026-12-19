package auth

import (
	"errors"
	"slices"
)

// Sign-up has one instance-wide mode and a per-provider choice:
//
//   - The mode says which paths may create accounts at all: none
//     (invitations only), direct (the sign-in page's own form), sso
//     (through identity providers) or both.
//   - A provider's New accounts setting says whether people may sign up
//     through it: on first sign-in (jit), only with an invitation, or
//     never. A provider can only add sign-up when the mode includes sso.
//
// Invitations work in every mode, except at providers set to never.
// Directories provision through their own setting, and guests providers
// admit guests, not accounts; neither is self-sign-up.
//
// Before modes existed, one registration switch opened both the form and
// every provider that followed it. The migration keeps each instance
// behaving as before: registration on becomes both, off becomes sso
// (providers set to first sign-in kept admitting people), and providers
// that followed the switch get the explicit value it meant.
const signupSchema = `
ALTER TABLE auth_settings ADD COLUMN IF NOT EXISTS signup_mode text;
UPDATE auth_providers p SET policy=jsonb_set(COALESCE(p.policy,'{}'::jsonb),'{provisioning}',to_jsonb(CASE WHEN s.registration THEN 'jit' ELSE 'invite' END))
 FROM auth_settings s WHERE s.signup_mode IS NULL AND p.kind NOT IN ('ldap','ad') AND COALESCE(p.policy->>'provisioning','')='';
UPDATE auth_settings SET signup_mode=CASE WHEN registration THEN 'both' ELSE 'sso' END WHERE signup_mode IS NULL;
ALTER TABLE auth_settings ALTER COLUMN signup_mode SET DEFAULT 'sso';
ALTER TABLE auth_settings ALTER COLUMN signup_mode SET NOT NULL;
`

// SignupState is a provider's effective sign-up, reported with it.
type SignupState struct {
	Open   bool   `json:"open"`
	Reason string `json:"reason"`
}

var signupModes = []string{"none", "direct", "sso", "both"}

func validSignupMode(mode string) error {
	if !slices.Contains(signupModes, mode) {
		return errors.New("Sign-up is none, direct, sso or both")
	}
	return nil
}

// directSignup reports whether the sign-in page's form creates accounts.
func directSignup(mode string) bool { return mode == "direct" || mode == "both" }

// ssoSignupOpen reports whether identity providers may create accounts
// for people without an invitation.
func ssoSignupOpen(mode string) bool { return mode == "sso" || mode == "both" }

// legacyMode applies the old registration switch to a mode: it turns
// direct sign-up on or off and leaves sign-up through providers as is.
func legacyMode(mode string, registration bool) string {
	sso := ssoSignupOpen(mode)
	switch {
	case registration && sso:
		return "both"
	case registration:
		return "direct"
	case sso:
		return "sso"
	}
	return "none"
}

// providerSignup reports whether people without an invitation may sign up
// through a provider, and says why in words. Provisioning "" is kept for
// API clients written before modes: it follows direct sign-up, as it
// followed the registration switch.
// customerSignupOpen says whether a Customers provider may make new
// customers: exactly when it could make new accounts at all, under the
// instance's sign-up mode and its own provisioning.
func customerSignupOpen(mode string, p Provider) bool {
	p.Policy.Customers, p.Policy.Guests, p.Policy.ShareUsers = false, false, false
	open, _ := providerSignup(mode, p)
	return open
}

func providerSignup(mode string, p Provider) (bool, string) {
	switch {
	case p.Kind == "ldap" || p.Kind == "ad":
		if p.Directory.Provision {
			return false, "Accounts come from directory provisioning, not sign-up"
		}
		return false, "Only existing accounts can sign in"
	case p.Policy.Guests:
		return false, "New sign-ins become guests of the apps that admit them"
	case p.Policy.Customers:
		if !customerSignupOpen(mode, p) {
			return false, "Only existing customers can sign in: the instance's sign-up mode or the provider's provisioning keeps new people out"
		}
		if p.Policy.Approval == "none" {
			return true, "New sign-ins become customers of the support portal at once, without approval"
		}
		return true, "New sign-ins become customers of the support portal after an administrator approves them"
	case p.Policy.ShareUsers:
		return false, "New sign-ins become Share Users of the shares granted to them"
	case p.Policy.Provisioning == "off":
		return false, "Only existing accounts can sign in"
	case p.Policy.Provisioning == "invite":
		return false, "People need an invitation"
	case !ssoSignupOpen(mode):
		return false, "People need an invitation: the instance does not allow sign-up through providers"
	case p.Policy.Provisioning == "jit":
		return true, "People can sign up at their first sign-in"
	case directSignup(mode):
		return true, "People can sign up at their first sign-in (follows direct sign-up)"
	}
	return false, "People need an invitation (follows direct sign-up, which is off)"
}
