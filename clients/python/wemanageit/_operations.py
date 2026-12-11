# Generated from the WeManageIt API catalog by `go run ./cmd/clients`. Do not edit.
"""Every API operation an API key may call, named as in ``wmi call`` (in snake case)."""

from typing import Any, Mapping, Optional


class Operations:
    def call(self, method: str, path: str, query: Optional[Mapping[str, Any]] = None, body: Any = None) -> Any:  # pragma: no cover
        raise NotImplementedError

    def list_git_webhook_triggers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Git webhook triggers.

        Secrets are never returned.

        ``GET /api/webhooks`` · requires administrator.
        """
        return self.call("GET", "/api/webhooks", query, None)

    def create_git_webhook_trigger(self, body: Any) -> Any:
        """Create a Git webhook trigger.

        Generate a secret separately. action checkout.pull targets a checkout of the repository and pulls the pushed commit; on a Builder with a saved command it runs that command after a fresh clone.

        ``POST /api/webhooks`` · requires administrator.
        Body schema: ``WebhookInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/webhooks", None, body)

    def update_git_webhook_trigger(self, id: str, body: Any) -> Any:
        """Update a Git webhook trigger.

        Current version required; saving assigns ownership to the current administrator.

        ``PUT /api/webhooks/{id}`` · requires administrator.
        Body schema: ``WebhookInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/webhooks/{id}", {"id": id}), None, body)

    def delete_git_webhook_trigger(self, id: str, body: Any) -> Any:
        """Delete a Git webhook trigger.

        Deletes history; accepted jobs continue.

        ``DELETE /api/webhooks/{id}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/webhooks/{id}", {"id": id}), None, body)

    def rotate_webhook_secret(self, id: str, body: Any) -> Any:
        """Rotate webhook secret.

        Returned once; invalidates the old secret immediately and increments version.

        ``POST /api/webhooks/{id}/secret`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/webhooks/{id}/secret", {"id": id}), None, body)

    def read_webhook_deliveries(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read webhook deliveries.

        Newest first, 50 per page; nextCursor=0 ends pagination.

        ``GET /api/webhooks/{id}/deliveries`` · requires administrator.
        """
        return self.call("GET", self._path("/api/webhooks/{id}/deliveries", {"id": id}), query, None)

    def list_resource_syncs(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Resource Syncs.

        ``GET /api/gitops/syncs`` · requires administrator.
        """
        return self.call("GET", "/api/gitops/syncs", query, None)

    def create_resource_sync(self, body: Any) -> Any:
        """Create a Resource Sync.

        ``POST /api/gitops/syncs`` · requires administrator.
        Body schema: ``ResourceSyncInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/gitops/syncs", None, body)

    def update_resource_sync(self, id: str, body: Any) -> Any:
        """Update a Resource Sync.

        Current version required.

        ``PUT /api/gitops/syncs/{id}`` · requires administrator.
        Body schema: ``ResourceSyncInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/gitops/syncs/{id}", {"id": id}), None, body)

    def delete_resource_sync(self, id: str) -> Any:
        """Delete a Resource Sync.

        ``DELETE /api/gitops/syncs/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/gitops/syncs/{id}", {"id": id}), None, None)

    def read_resource_sync_plan(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Resource Sync plan.

        ``GET /api/gitops/syncs/{id}/plan`` · requires administrator.
        """
        return self.call("GET", self._path("/api/gitops/syncs/{id}/plan", {"id": id}), query, None)

    def queue_resource_sync_plan(self, id: str) -> Any:
        """Queue a Resource Sync plan.

        ``POST /api/gitops/syncs/{id}/refresh`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/gitops/syncs/{id}/refresh", {"id": id}), None, None)

    def apply_reviewed_resource_sync_plan(self, id: str, body: Any) -> Any:
        """Apply a reviewed Resource Sync plan.

        Requires the exact reviewed digest; current state is rechecked.

        ``POST /api/gitops/syncs/{id}/apply`` · requires administrator.
        Body schema: ``PlanApproval`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/gitops/syncs/{id}/apply", {"id": id}), None, body)

    def list_git_ops_automation(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List GitOps automation.

        Polling, reconciliation, change windows and Git-only locks for Git repositories and Resource Syncs, with each target's latest automatic run.

        ``GET /api/gitops/automations`` · requires administrator.
        """
        return self.call("GET", "/api/gitops/automations", query, None)

    def save_git_ops_automation(self, kind: str, id: str, body: Any) -> Any:
        """Save GitOps automation.

        kind is repository, sync or stack (a Git Stack). version=0 creates; updates require the current version. pollMinutes 1–1440 and reconcileMinutes 5–10080 (0 turns either off). autoApply applies Resource Sync plans without review, and deploys a Git Stack's new commits (without it a new commit is only reported; reconciliation needs it). Windows use days sun–sat and HH:MM in timezone. Saving makes you the actor for automatic runs.

        ``PUT /api/gitops/automations/{kind}/{id}`` · requires administrator.
        Body schema: ``GitOpsAutomationInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/gitops/automations/{kind}/{id}", {"kind": kind, "id": id}), None, body)

    def delete_git_ops_automation(self, kind: str, id: str, body: Any) -> Any:
        """Delete GitOps automation.

        Current version required. Removes polling, reconciliation, windows and Git-only locks for the target.

        ``DELETE /api/gitops/automations/{kind}/{id}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/gitops/automations/{kind}/{id}", {"kind": kind, "id": id}), None, body)

    def run_git_ops_automation_now(self, kind: str, id: str) -> Any:
        """Run GitOps automation now.

        Queues the automatic action as you: a repository's deploy (or sync), or a sync's reconcile (or plan). Manual runs are not limited by change windows.

        ``POST /api/gitops/automations/{kind}/{id}/run`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/gitops/automations/{kind}/{id}/run", {"kind": kind, "id": id}), None, None)

    def export_declarative_configuration(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Export declarative configuration.

        ``GET /api/gitops/export`` · requires administrator.
        """
        return self.call("GET", "/api/gitops/export", query, None)

    def read_current_identity(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read current identity.

        API keys return their effective role, capped by the owner's current role.

        ``GET /api/me`` · requires any role.
        """
        return self.call("GET", "/api/me", query, None)

    def read_your_date_and_time_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read your date and time settings.

        own is your choice and instance the administrator's default; a field set to auto in own uses instance, and auto in both uses the browser (UTC with ISO dates in emails and reports).

        ``GET /api/me/datetime`` · requires any role.
        """
        return self.call("GET", "/api/me/datetime", query, None)

    def save_your_date_and_time_settings(self, body: Any) -> Any:
        """Save your date and time settings.

        timeZone (auto or an IANA zone), dateFormat (auto, ymd, dmy, mdy or dmony), clock (auto, 12 or 24) and weekStart (auto, monday, sunday or saturday); empty fields are auto. Follows your account to every browser, and to the emails and digests sent to you. API values stay RFC 3339 in UTC.

        ``PUT /api/me/datetime`` · requires any role.
        Body schema: ``DateTimePrefs`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/me/datetime", None, body)

    def read_your_sections(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read your sections.

        The workspaces and pages you hid (hidden; workspace or workspace/page, such as observe or observe/alert-rules), whether your sidebar is collapsed, and locks: the sections an administrator set to Always Shown or Always Hidden for you, with where it was set (user, group, instance, workspace or page) and conflict when your groups disagree. Also in GET /api/me as sections.

        ``GET /api/me/sections`` · requires any role.
        """
        return self.call("GET", "/api/me/sections", query, None)

    def save_your_sections(self, body: Any) -> Any:
        """Save your sections.

        hidden (up to 500 section names) and sidebarCollapsed. A preference, not a permission: hidden sections leave the sidebar, search, widgets, counts and notifications, except critical ones and on-call pages, and the API still answers. Locks decide the sections they name.

        ``PUT /api/me/sections`` · requires any role.
        Body schema: ``SectionPrefs`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/me/sections", None, body)

    def read_your_quick_access(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read your Quick Access.

        Your favourite pages (docs/QUICK-ACCESS.md), workspace by workspace in your order: kind page or view, pageKey (the page's section, workspace/page such as observe/alert-rules), href (a view's in-app link), label (your own name, empty for the page's title), position within its workspace, and hiddenByAdmin when an administrator set the page or its workspace to Always Hidden for you (kept, not shown). Also limit, the most entries you may keep, and recent, how many recently opened pages the menu lists. Also in GET /api/me as quickAccess. Only ever your own entries.

        ``GET /api/me/quick-access`` · requires any role.
        """
        return self.call("GET", "/api/me/quick-access", query, None)

    def save_your_quick_access(self, body: Any) -> Any:
        """Save your Quick Access.

        Replaces the whole list in the order given (the order within each workspace is kept), so one call reorders it. items name existing entries by id to keep them; entries not listed are removed. recent 0–20 sets the Recent list's length. 400 for an invalid entry (see POST /api/me/quick-access/items), 409 for a duplicate or more entries than limit.

        ``PUT /api/me/quick-access`` · requires any role.
        Body schema: ``QuickAccessSave`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/me/quick-access", None, body)

    def add_to_your_quick_access(self, body: Any) -> Any:
        """Add to your Quick Access.

        Adds an entry at the end of its workspace. kind page with pageKey (workspace/page in a workspace this server has), or kind view with pageKey and href: an in-app link starting with # or / only; absolute URLs, //host links, javascript: and other schemes, spaces and query parameters named like secrets are refused. label up to 80 characters; labels and links holding API keys or tokens are refused. 409 when it is already there or you have limit entries. A favourite is a shortcut, never a permission.

        ``POST /api/me/quick-access/items`` · requires any role.
        Body schema: ``QuickAccessInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/me/quick-access/items", None, body)

    def rename_quick_access_entry(self, id: str, body: Any) -> Any:
        """Rename a Quick Access entry.

        label up to 80 characters on one line; empty shows the page's title again. 404 for an entry that is not yours.

        ``PUT /api/me/quick-access/items/{id}`` · requires any role.
        Body schema: ``QuickAccessRename`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/me/quick-access/items/{id}", {"id": id}), None, body)

    def remove_quick_access_entry(self, id: str) -> Any:
        """Remove a Quick Access entry.

        Removes it from your Quick Access only; the page is untouched. 404 for an entry that is not yours.

        ``DELETE /api/me/quick-access/items/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/me/quick-access/items/{id}", {"id": id}), None, None)

    def move_quick_access_entry(self, id: str, body: Any) -> Any:
        """Move a Quick Access entry.

        Places the entry at position (from 0) among the entries of its workspace; positions past either end go to that end. 404 for an entry that is not yours.

        ``POST /api/me/quick-access/items/{id}/move`` · requires any role.
        Body schema: ``QuickAccessMove`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/me/quick-access/items/{id}/move", {"id": id}), None, body)

    def list_default_favourites(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List default favourites.

        The favourites administrators give everyone (scope instance), a group or one person (scope user), with the same Applies To as Sections: kind page or view, pageKey, href for a view, label and position within its target. Each person receives each default once, the next time their Quick Access is read; a default they remove is never added again (docs/QUICK-ACCESS.md).

        ``GET /api/quick-access/defaults`` · requires administrator.
        """
        return self.call("GET", "/api/quick-access/defaults", query, None)

    def add_default_favourite(self, body: Any) -> Any:
        """Add a default favourite.

        scope instance, group or user with scopeId, and an entry as for POST /api/me/quick-access/items (kind page or view, pageKey, href, label, with the same checks on links and secrets). At most 50 per target. 404 for a group or person that does not exist, 409 when the target already has it. Audited as settings.quick-access-defaults.

        ``POST /api/quick-access/defaults`` · requires administrator.
        Body schema: ``QuickAccessDefaultInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/quick-access/defaults", None, body)

    def remove_default_favourite(self, id: str) -> Any:
        """Remove a default favourite.

        Stops the default reaching anyone new. People who already received it keep their entry. Audited as settings.quick-access-defaults.

        ``DELETE /api/quick-access/defaults/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/quick-access/defaults/{id}", {"id": id}), None, None)

    def reset_person_s_second_factors(self, id: str, body: Any) -> Any:
        """Reset a person's second factors.

        Removes another person's authenticator, passkeys and recovery codes and signs them out everywhere. Needs a sign-in within five minutes and a reason (5–500 characters), recorded in the audit log; 400 for your own account.

        ``POST /api/users/{id}/mfa/reset`` · requires administrator.
        Body schema: ``MFAResetInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/users/{id}/mfa/reset", {"id": id}), None, body)

    def set_person_s_email_address(self, id: str, body: Any) -> Any:
        """Set a person's email address.

        Needs a sign-in within five minutes. Empty removes it.

        ``PUT /api/users/{id}/email`` · requires administrator.
        Body schema: ``EmailInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/users/{id}/email", {"id": id}), None, body)

    def read_mail_server(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the mail server.

        The SMTP server account email is sent through; the password is never returned (hasPassword).

        ``GET /api/authentication/mail`` · requires administrator.
        """
        return self.call("GET", "/api/authentication/mail", query, None)

    def save_mail_server(self, body: Any) -> Any:
        """Save the mail server.

        Current version required; needs a sign-in within five minutes. security starttls, tls or none; an empty password keeps the stored one, clearPassword removes it; an empty host turns mail off.

        ``PUT /api/authentication/mail`` · requires administrator.
        Body schema: ``MailServerInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/authentication/mail", None, body)

    def send_test_message(self, body: Any) -> Any:
        """Send a test message.

        502 with the SMTP error when sending fails.

        ``POST /api/authentication/mail/test`` · requires administrator.
        Body schema: ``MailTest`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/authentication/mail/test", None, body)

    def explain_user_s_access(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Explain a user's access.

        Role and where it comes from (manual, default or a provider's role mappings, with the matched groups), linked identities with the groups they last reported, automation workspace memberships (direct or through a group), sessions, API keys (no secrets), second factors, and the operations the role may not call.

        ``GET /api/authentication/users/{id}/access`` · requires administrator.
        """
        return self.call("GET", self._path("/api/authentication/users/{id}/access", {"id": id}), query, None)

    def list_role_mappings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List role mappings.

        provider filters by provider ID.

        ``GET /api/authentication/mappings`` · requires administrator.
        """
        return self.call("GET", "/api/authentication/mappings", query, None)

    def simulate_role_mappings(self, body: Any) -> Any:
        """Simulate role mappings.

        Evaluates the saved rules, or a draft rules list, for a test subject's groups, and lists the users (from their recorded groups) whose role would change and why. Users without recorded groups are counted in unread. Changes nothing.

        ``POST /api/authentication/mappings/simulate`` · requires administrator.
        Body schema: ``MappingSimulation`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/authentication/mappings/simulate", None, body)

    def suggest_values_for_access_rules(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Suggest values for access rules.

        The list-valued claims (and the groups claim) the provider's 200 most recent sign-ins and its last test reported, with each value and how many people reported it, flagged when they look like IDs rather than names; the 20 most recent sign-ins, to try rules against; and how many group lists were incomplete or not yet read.

        ``GET /api/authentication/providers/{id}/access-hints`` · requires administrator.
        """
        return self.call("GET", self._path("/api/authentication/providers/{id}/access-hints", {"id": id}), query, None)

    def preview_renaming_generated_account_names(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Preview renaming generated account names.

        Lists the provider's linked accounts whose username is still the generated <kind>-<16 hex> name, with the name the claims of their last sign-in give them (suffixed when taken) and the accounts that cannot be renamed. Usernames set any other way are never listed.

        ``GET /api/authentication/providers/{id}/renames`` · requires administrator.
        """
        return self.call("GET", self._path("/api/authentication/providers/{id}/renames", {"id": id}), query, None)

    def check_provider_s_connection(self, id: str) -> Any:
        """Check a provider's connection.

        Discovery, endpoints, callback address, client credentials or directory bind, and CA validity, without signing anyone in. staged=true checks staged credentials.

        ``POST /api/authentication/providers/{id}/check`` · requires administrator.
        """
        return self.call("POST", self._path("/api/authentication/providers/{id}/check", {"id": id}), None, None)

    def preview_moving_people_to_another_provider(self, id: str, body: Any) -> Any:
        """Preview moving people to another provider.

        Each person needs an explicit subject at the target; emails and names are never matched. Lists conflicts (already linked, not linked to the source, listed twice). Changes nothing.

        ``POST /api/authentication/providers/{id}/migrations/preview`` · requires administrator.
        Body schema: ``ProviderMigration`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/authentication/providers/{id}/migrations/preview", {"id": id}), None, body)

    def list_provider_migrations(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List provider migrations.

        ``GET /api/authentication/providers/{id}/migrations`` · requires administrator.
        """
        return self.call("GET", self._path("/api/authentication/providers/{id}/migrations", {"id": id}), query, None)

    def list_role_mapping_history(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List role mapping history.

        provider selects the provider. Each version is the full rule set after one change, with who made it and why.

        ``GET /api/authentication/mappings/versions`` · requires administrator.
        """
        return self.call("GET", "/api/authentication/mappings/versions", query, None)

    def list_invitations(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List invitations.

        Tokens are never returned.

        ``GET /api/authentication/invitations`` · requires administrator.
        """
        return self.call("GET", "/api/authentication/invitations", query, None)

    def inspect_who_can_use_resource(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Inspect who can use a resource.

        method and path (a concrete path or the catalog template) name an operation; workspace names an automation workspace. Lists holders with where their access comes from, and accounts blocked by status or expiry. Without parameters, lists the operation catalog.

        ``GET /api/authentication/access`` · requires administrator.
        """
        return self.call("GET", "/api/authentication/access", query, None)

    def preview_offboarding(self, body: Any) -> Any:
        """Preview offboarding.

        Per account: sessions, API keys, pending sign-ins, live terminals, queued and running jobs, workspace memberships, open invitations they created, active elevations, linked identities and everything they own (found through owner columns), with why it cannot proceed (owned items without transferTo, yourself, the last administrator). providerId limits it to one linked sign-in.

        ``POST /api/authentication/offboarding/preview`` · requires administrator.
        Body schema: ``OffboardInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/authentication/offboarding/preview", None, body)

    def report_account_lifecycle(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Report account lifecycle.

        dormantDays (default 90): active accounts not seen for that long; accounts expiring within 14 days; pending, suspended and ownerless (non-administrator) accounts.

        ``GET /api/authentication/lifecycle`` · requires administrator.
        """
        return self.call("GET", "/api/authentication/lifecycle", query, None)

    def list_access_reviews(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List access reviews.

        Open reviews first, with progress counts.

        ``GET /api/authentication/reviews`` · requires administrator.
        """
        return self.call("GET", "/api/authentication/reviews", query, None)

    def read_access_review(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an access review.

        With every item, its snapshot at the start, decision, note and who decided.

        ``GET /api/authentication/reviews/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/authentication/reviews/{id}", {"id": id}), query, None)

    def decide_review_item(self, id: str, user: str, body: Any) -> Any:
        """Decide a review item.

        retain or revoke, with an optional note. The assigned reviewer or an administrator decides while the review is open; nobody decides about their own account (403). Takes effect when the review closes.

        ``PUT /api/authentication/reviews/{id}/items/{user}`` · requires any role.
        Body schema: ``ReviewDecision`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/authentication/reviews/{id}/items/{user}", {"id": id, "user": user}), None, body)

    def read_security_policy(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the security policy.

        Session lifetimes, factor requirements by role, passwordless sign-in, step-up operations, elevation limits and history retention.

        ``GET /api/authentication/policy`` · requires administrator.
        """
        return self.call("GET", "/api/authentication/policy", query, None)

    def list_security_policy_changes(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List security policy changes.

        Before and after of security policy, provider policy and manual role changes, with who made them. kind filters. Kept for historyDays.

        ``GET /api/authentication/policy/history`` · requires administrator.
        """
        return self.call("GET", "/api/authentication/policy/history", query, None)

    def summarize_identity_security(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Summarize identity security.

        Administrators (without a second factor, granted by mappings, dormant), people who cannot meet the factor policy, failing providers, unused API keys, emergency accounts and when they were last tested, local administrators, elevations and suspicious sign-ins, with findings in words.

        ``GET /api/authentication/security-summary`` · requires administrator.
        """
        return self.call("GET", "/api/authentication/security-summary", query, None)

    def list_every_session(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List every session.

        Signed-in sessions of every account, with browser, address, method and assurance. Tokens are never returned.

        ``GET /api/authentication/sessions`` · requires administrator.
        """
        return self.call("GET", "/api/authentication/sessions", query, None)

    def list_elevation_requests(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List elevation requests.

        Every request with its approvals, state and timing, and the audited actions taken while it was active.

        ``GET /api/authentication/elevations`` · requires administrator.
        """
        return self.call("GET", "/api/authentication/elevations", query, None)

    def list_environments(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List environments.

        Never returns TLS credentials.

        ``GET /api/environments`` · requires any role.
        """
        return self.call("GET", "/api/environments", query, None)

    def create_environment(self, body: Any) -> Any:
        """Create an environment.

        ``POST /api/environments`` · requires administrator.
        Body schema: ``EnvironmentInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/environments", None, body)

    def update_environment(self, id: str, body: Any) -> Any:
        """Update an environment.

        Omit tls to retain credentials.

        ``PUT /api/environments/{id}`` · requires administrator.
        Body schema: ``EnvironmentInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}", {"id": id}), None, body)

    def forget_environment(self, id: str) -> Any:
        """Forget an environment.

        Does not remove engine workloads; referenced environments cannot be removed.

        ``DELETE /api/environments/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/environments/{id}", {"id": id}), None, None)

    def set_security_restrictions(self, id: str, body: Any) -> Any:
        """Set security restrictions.

        Docker environments only (404 otherwise). Each deny flag refuses, for everyone including administrators: bind mounts (named volumes stay allowed), privileged containers, host network/PID/IPC/UTS/user namespaces, host devices and GPUs, added capabilities with security options and sysctls, and container and server terminals and commands; denyHostShells refuses only the agent's own Server shells (so Teleport terminals stay allowed) and denyTeleport refuses Server terminals through Teleport. Container creates and replacements answer 403; Compose deployments, Git deployments, Resource Syncs, Procedures and moves fail with the reason. Audited.

        ``PUT /api/environments/{id}/security`` · requires administrator.
        Body schema: ``EnvironmentSecurity`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/security", {"id": id}), None, body)

    def read_docker_engine_health(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Docker engine health.

        engine is Docker or Podman (from the engine's version components) with its apiVersion. Answered from Core's cache of the Server's state (docs/CACHE.md): X-WMI-State-Source (cache, live or direct), X-WMI-State-At and X-WMI-State-Age (seconds) say how old it is, and X-WMI-State-Error the last refresh's error; 503 with Retry-After while a first read of an unreachable Server is pending.

        ``GET /api/environments/{id}/health`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/health", {"id": id}), query, None)

    def read_all_running_containers_statistics(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read all running containers' statistics.

        One sample per running container, like docker stats: CPU (percent of one core), memory without reclaimable cache and its limit, cumulative network and block I/O, and processes. Sampled eight at a time; a container whose sample fails carries error instead of stats.

        ``GET /api/environments/{id}/stats`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/stats", {"id": id}), query, None)

    def read_container_s_statistics(self, id: str, container: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a container's statistics.

        One sample: CPU, memory, per-interface network counters (bytes, packets, errors, drops), block I/O and processes. Counters are cumulative since the container started; compare samples for rates.

        ``GET /api/environments/{id}/containers/{container}/stats`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/containers/{container}/stats", {"id": id, "container": container}), query, None)

    def duplicate_container(self, id: str, container: str, body: Any) -> Any:
        """Duplicate a container.

        Queues a container.create execution with a copy of the full configuration, including settings the editor does not show, under name. Named volumes and bind mounts are shared with the original and anonymous volumes start empty; the copy leaves its Compose project and gets its own hostname and addresses. keepPorts keeps the published host ports (which must be free); otherwise none are published. start starts it. Environment restrictions apply (403).

        ``POST /api/environments/{id}/containers/{container}/duplicate`` · requires administrator.
        Body schema: ``DuplicateInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/containers/{container}/duplicate", {"id": id, "container": container}), None, body)

    def list_docker_containers(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Docker containers.

        Engine response fields may vary by API version. Answered from Core's cache of the Server's state (docs/CACHE.md): X-WMI-State-Source (cache, live or direct), X-WMI-State-At and X-WMI-State-Age (seconds) say how old it is, and X-WMI-State-Error the last refresh's error; 503 with Retry-After while a first read of an unreachable Server is pending.

        ``GET /api/environments/{id}/containers`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/containers", {"id": id}), query, None)

    def page_docker_containers(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Page Docker containers.

        Filtered, sorted and paged by Core for very large hosts. q matches name, image or ID; state filters (states counts every match by state); sort name, image, state or created; order asc or desc; limit 1–200 (default 50); offset. Answered from Core's cache of the Server's state (docs/CACHE.md): X-WMI-State-Source (cache, live or direct), X-WMI-State-At and X-WMI-State-Age (seconds) say how old it is, and X-WMI-State-Error the last refresh's error; 503 with Retry-After while a first read of an unreachable Server is pending.

        ``GET /api/environments/{id}/containers/page`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/containers/page", {"id": id}), query, None)

    def queue_container_creation(self, id: str, body: Any) -> Any:
        """Queue container creation.

        Supports optional image pull and startup. Credentials from a matching container registry are applied to the pull.

        ``POST /api/environments/{id}/containers`` · requires administrator.
        Body schema: ``ContainerInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/containers", {"id": id}), None, body)

    def read_editable_container_definition(self, id: str, container: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read editable container definition.

        May contain secrets. Use returned revision for replacement.

        ``GET /api/environments/{id}/containers/{container}/definition`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/containers/{container}/definition", {"id": id, "container": container}), query, None)

    def queue_container_replacement(self, id: str, container: str, body: Any) -> Any:
        """Queue container replacement.

        Requires current revision and confirm=true. Preserves unsupported settings and existing storage.

        ``POST /api/environments/{id}/containers/{container}/replace`` · requires administrator.
        Body schema: ``ContainerReplacement`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/containers/{container}/replace", {"id": id, "container": container}), None, body)

    def run_container_lifecycle_action(self, id: str, container: str, action: str) -> Any:
        """Run a container lifecycle action.

        start, stop, restart, pause, unpause, kill or remove. kill sends SIGKILL, or ?signal= a name (SIGHUP, HUP) or number (1–64). remove requires the administrator role and container removal on in Settings (403), and removes only standalone containers: Stack, Compose, Swarm, Kubernetes and Komodo or Coolify containers are refused (409) with the reason. A running container needs force=true, which sends its stop signal, waits up to its stop timeout (at most 180 s) and then kills it; volumes=true also removes its anonymous volumes. Named volumes are always kept. Audited with force and volumes.

        ``POST /api/environments/{id}/containers/{container}/{action}`` · requires operator or administrator.
        """
        return self.call("POST", self._path("/api/environments/{id}/containers/{container}/{action}", {"id": id, "container": container, "action": action}), None, None)

    def preview_container_removal(self, id: str, container: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Preview a container removal.

        Name, image, Server, state and stop timeout, whether removal is on in Settings (allowed), what manages the container when it is not standalone (managedBy, with the reason), and its volumes, anonymous or named.

        ``GET /api/environments/{id}/containers/{container}/removal`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/containers/{container}/removal", {"id": id, "container": container}), query, None)

    def read_bounded_container_logs(self, id: str, container: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read bounded container logs.

        The last tail lines (default 500, at most 10000) in the since–until range, from stdout, stderr or both, optionally filtered by q (a substring, or a regular expression with regex=true; ignoreCase, invert). lines counts the lines read and matched those returned; limited means older lines exist. Readable by the role chosen in Settings (operators and administrators by default).

        ``GET /api/environments/{id}/containers/{container}/logs`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/containers/{container}/logs", {"id": id, "container": container}), query, None)

    def list_container_s_processes(self, id: str, container: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a container's processes.

        docker top: titles and one row per process. For operators and above, or people with the processes permission on the server.

        ``GET /api/environments/{id}/containers/{container}/processes`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/containers/{container}/processes", {"id": id, "container": container}), query, None)

    def inspect_container(self, id: str, container: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Inspect a container.

        Raw Docker inspection with environment values masked. reveal=true shows them to administrators unless Settings forbid it, and is audited. Readable by the role chosen in Settings (administrators by default).

        ``GET /api/environments/{id}/containers/{container}/inspect`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/containers/{container}/inspect", {"id": id, "container": container}), query, None)

    def read_container_s_runtime_identity(self, id: str, container: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a container's runtime identity.

        Image and image ID, state, health, start and exit, restart count and policy, CPU and memory limits, Compose project and service, ports, networks and mounts, with a CPU and memory sample when running (usage is absent when the engine gives none). No environment values, command line or other labels. Bind-mount host paths are for administrators.

        ``GET /api/environments/{id}/containers/{container}/summary`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/containers/{container}/summary", {"id": id, "container": container}), query, None)

    def run_command_in_container(self, id: str, container: str, body: Any) -> Any:
        """Run a command in a container.

        Runs once without a terminal, like docker exec, as a container.exec execution with streamed output. shell=true runs command with /bin/sh -c; otherwise args, or command split on spaces, run directly. A non-zero exit status fails the execution; cancelling stops following but may leave the command running. 403 when container terminals are disabled; 409 when the container is not running.

        ``POST /api/environments/{id}/containers/{container}/exec`` · requires administrator.
        Body schema: ``ExecInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/containers/{container}/exec", {"id": id, "container": container}), None, body)

    def queue_public_image_pull(self, id: str, body: Any) -> Any:
        """Queue a public-image pull.

        Despite the historical name, private images work too: credentials from a container registry matching the image host and environment are applied when the pull runs.

        ``POST /api/environments/{id}/images/pull`` · requires administrator.
        Body schema: ``ImagePull`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/images/pull", {"id": id}), None, body)

    def list_local_images(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List local images.

        Newest first. containers counts the containers (running or not) using each image; dangling images have no tags. Answered from Core's cache of the Server's state (docs/CACHE.md): X-WMI-State-Source (cache, live or direct), X-WMI-State-At and X-WMI-State-Age (seconds) say how old it is, and X-WMI-State-Error the last refresh's error; 503 with Retry-After while a first read of an unreachable Server is pending.

        ``GET /api/environments/{id}/images`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/images", {"id": id}), query, None)

    def inspect_image(self, id: str, image: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Inspect an image.

        Raw Docker inspection; may contain build arguments or environment values baked into the image.

        ``GET /api/environments/{id}/images/{image}/inspect`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/images/{image}/inspect", {"id": id, "image": image}), query, None)

    def read_image_layers(self, id: str, image: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read image layers.

        Build history, newest layer first. createdBy may contain build arguments.

        ``GET /api/environments/{id}/images/{image}/history`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/images/{image}/history", {"id": id, "image": image}), query, None)

    def remove_image(self, id: str, image: str, body: Any) -> Any:
        """Remove an image.

        Body optional. tag untags one reference of this image instead of removing it. Images used by containers or with several tags return 409 unless force is set.

        ``DELETE /api/environments/{id}/images/{image}`` · requires administrator.
        Body schema: ``ImageRemoval`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/images/{image}", {"id": id, "image": image}), None, body)

    def queue_image_prune(self, id: str, body: Any) -> Any:
        """Queue an image prune.

        Body optional. Removes dangling images, or with all=true every image no container uses. The job reports reclaimed space.

        ``POST /api/environments/{id}/images/prune`` · requires administrator.
        Body schema: ``ImagePrune`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/images/prune", {"id": id}), None, body)

    def check_images_for_updates(self, id: str) -> Any:
        """Check images for updates.

        Compares each tagged image's pulled digest with the digest its registry serves now (at most 100 tags), using matching registry credentials or anonymous access. Nothing is pulled. status is current, available, local or error.

        ``POST /api/environments/{id}/images/updates`` · requires operator or administrator.
        """
        return self.call("POST", self._path("/api/environments/{id}/images/updates", {"id": id}), None, None)

    def list_docker_networks(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Docker networks.

        Every network with its driver, scope, flags, subnets, options, labels and attached containers with their addresses. predefined marks bridge, host and none. Answered from Core's cache of the Server's state (docs/CACHE.md): X-WMI-State-Source (cache, live or direct), X-WMI-State-At and X-WMI-State-Age (seconds) say how old it is, and X-WMI-State-Error the last refresh's error; 503 with Retry-After while a first read of an unreachable Server is pending.

        ``GET /api/environments/{id}/networks`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/networks", {"id": id}), query, None)

    def create_docker_network(self, id: str, body: Any) -> Any:
        """Create a Docker network.

        driver defaults to bridge (macvlan, ipvlan and plugin drivers work where the engine supports them; overlay needs Swarm). subnets take CIDR subnets with an optional gateway and IP range inside them. options are driver options, such as parent for macvlan.

        ``POST /api/environments/{id}/networks`` · requires administrator.
        Body schema: ``NetworkInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/networks", {"id": id}), None, body)

    def remove_unused_docker_networks(self, id: str) -> Any:
        """Remove unused Docker networks.

        Removes every network no container uses; predefined networks stay.

        ``POST /api/environments/{id}/networks/prune`` · requires administrator.
        """
        return self.call("POST", self._path("/api/environments/{id}/networks/prune", {"id": id}), None, None)

    def inspect_docker_network(self, id: str, network: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Inspect a Docker network.

        Docker's raw network inspection, by ID or name.

        ``GET /api/environments/{id}/networks/{network}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/networks/{network}", {"id": id, "network": network}), query, None)

    def remove_docker_network(self, id: str, network: str) -> Any:
        """Remove a Docker network.

        409 while containers are attached; predefined networks cannot be removed.

        ``DELETE /api/environments/{id}/networks/{network}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/networks/{network}", {"id": id, "network": network}), None, None)

    def list_docker_volumes(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Docker volumes.

        Every volume with its driver, mountpoint, options, labels and the containers mounting it. Query sizes=true also measures disk usage (slow on large hosts); size is -1 when not measured. anonymous marks volumes Docker named itself. Answered from Core's cache of the Server's state (docs/CACHE.md): X-WMI-State-Source (cache, live or direct), X-WMI-State-At and X-WMI-State-Age (seconds) say how old it is, and X-WMI-State-Error the last refresh's error; 503 with Retry-After while a first read of an unreachable Server is pending.

        ``GET /api/environments/{id}/volumes`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/volumes", {"id": id}), query, None)

    def create_docker_volume(self, id: str, body: Any) -> Any:
        """Create a Docker volume.

        driver defaults to local. options are driver options, such as type, device and o for NFS through the local driver. 409 when the name exists.

        ``POST /api/environments/{id}/volumes`` · requires administrator.
        Body schema: ``VolumeInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/volumes", {"id": id}), None, body)

    def remove_unused_docker_volumes(self, id: str, body: Any) -> Any:
        """Remove unused Docker volumes.

        Removes unused anonymous volumes, or every unused volume with all=true (Docker API 1.42 and later). Body is optional.

        ``POST /api/environments/{id}/volumes/prune`` · requires administrator.
        Body schema: ``VolumePruneInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/volumes/prune", {"id": id}), None, body)

    def inspect_docker_volume(self, id: str, volume: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Inspect a Docker volume.

        Docker's raw volume inspection.

        ``GET /api/environments/{id}/volumes/{volume}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/volumes/{volume}", {"id": id, "volume": volume}), query, None)

    def remove_docker_volume(self, id: str, volume: str) -> Any:
        """Remove a Docker volume.

        409 while a container (running or stopped) uses it. Deletes the volume's data.

        ``DELETE /api/environments/{id}/volumes/{volume}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/volumes/{volume}", {"id": id, "volume": volume}), None, None)

    def attach_volume_to_container(self, id: str, volume: str, body: Any) -> Any:
        """Attach a volume to a container.

        Queues a container replacement that adds the mount at target and keeps every other setting. container is a name or ID. 409 when the target is taken, the volume is already mounted or a Git deployment manages the container.

        ``POST /api/environments/{id}/volumes/{volume}/attach`` · requires administrator.
        Body schema: ``VolumeAttachment`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/volumes/{volume}/attach", {"id": id, "volume": volume}), None, body)

    def connect_or_disconnect_container(self, id: str, network: str, action: str, body: Any) -> Any:
        """Connect or disconnect a container.

        action connect (optional aliases and fixed ipv4 or ipv6 addresses) or disconnect (force for containers that are not running cleanly). container is a name or ID.

        ``POST /api/environments/{id}/networks/{network}/{action}`` · requires administrator.
        Body schema: ``NetworkConnection`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/networks/{network}/{action}", {"id": id, "network": network, "action": action}), None, body)

    def read_image_update_status(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read image update status.

        Each image has pinning: digest, version, floating (a tag that moves: latest, a major or minor version, a channel or codename) or untagged, with the risk and the reference pinned to the registry digest; risky counts flagged images. Settings of the scheduled check (the notification address is never returned), the latest result for every image containers use, automatic update policies, the last 50 events and data decisions (pending, then the 20 latest made) left by rollbacks after the new version could write data. state is current, available, local or error; outdated lists containers still running the old digest.

        ``GET /api/image-updates`` · requires any role.
        """
        return self.call("GET", "/api/image-updates", query, None)

    def save_image_update_settings(self, body: Any) -> Any:
        """Save image update settings.

        Current version required. intervalMinutes 15–10080. notifyUrl (http or https) receives JSON with a text summary for newly found updates; it is encrypted and never listed. clearNotify removes it. healthSeconds 0–1800 (kept when omitted) is how long updated containers must stay healthy.

        ``PUT /api/image-updates/settings`` · requires administrator.
        Body schema: ``ImageUpdateSettingsInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/image-updates/settings", None, body)

    def queue_image_update_check(self, body: Any = None) -> Any:
        """Queue an image update check.

        Body optional. Checks one environment (environmentId) or all Docker environments. apply also queues automatic updates. Operators can use the on-demand per-environment check instead.

        ``POST /api/image-updates/check`` · requires administrator.
        Body schema: ``ImageUpdateCheck`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/image-updates/check", None, body)

    def turn_on_automatic_image_updates(self, body: Any) -> Any:
        """Turn on automatic image updates.

        kind container (target is the container name, with environmentId) or stack (target is the saved stack ID; excluded lists services never updated automatically; fullStack redeploys every other service when any has a new image, instead of only those that do). Automatic updates run as you.

        ``PUT /api/image-updates/policies`` · requires administrator.
        Body schema: ``ImageUpdatePolicyInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/image-updates/policies", None, body)

    def turn_off_automatic_image_updates(self, id: str) -> Any:
        """Turn off automatic image updates.

        ``DELETE /api/image-updates/policies/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/image-updates/policies/{id}", {"id": id}), None, None)

    def update_with_fresh_images_now(self, body: Any) -> Any:
        """Update with fresh images now.

        Pulls the images again and redeploys one container (with its current configuration) or stack (except excluded services), then watches the containers for the health window and rolls back to the previous images when they stop running or turn unhealthy. 409 when the backup gate blocks it, with why, or while a data decision for it is pending.

        ``POST /api/image-updates/apply`` · requires administrator.
        Body schema: ``ImageUpdateApply`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/image-updates/apply", None, body)

    def decide_about_data_after_rollback(self, id: str, body: Any) -> Any:
        """Decide about data after a rollback.

        decision keep (the data as the new version left it) or restore (from the backup before the update, done as a reviewed restore); note optional. Updates of the container or stack resume. 409 once decided.

        ``POST /api/image-updates/decisions/{id}`` · requires administrator.
        Body schema: ``ImageUpdateDecisionInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/image-updates/decisions/{id}", {"id": id}), None, body)

    def list_volume_protection_plans(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List volume protection plans.

        The cluster's plans with their 20 latest snapshot, drill and restore runs (consistency, snapshots, evidence). verified marks a plan whose latest snapshot set passed a restore drill.

        ``GET /api/environments/{id}/kubernetes/protection`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/protection", {"id": id}), query, None)

    def create_volume_protection_plan(self, id: str, body: Any) -> Any:
        """Create a volume protection plan.

        Directly connected clusters only. namespace, pvcs (1–50), mode quiesce (workloads deployment/NAME or statefulset/NAME scaled to 0 while snapshots are taken) or crash, snapshotClass optional, keep 1–100, verify optional (image, command, timeoutSeconds 10–21600).

        ``POST /api/environments/{id}/kubernetes/protection`` · requires administrator.
        Body schema: ``KubernetesProtectionPlan`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/protection", {"id": id}), None, body)

    def change_volume_protection_plan(self, plan: str, body: Any) -> Any:
        """Change a volume protection plan.

        Current version required.

        ``PUT /api/kubernetes-protection/{plan}`` · requires administrator.
        Body schema: ``KubernetesProtectionPlan`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/kubernetes-protection/{plan}", {"plan": plan}), None, body)

    def remove_volume_protection_plan(self, plan: str) -> Any:
        """Remove a volume protection plan.

        Its snapshots stay in the cluster.

        ``DELETE /api/kubernetes-protection/{plan}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/kubernetes-protection/{plan}", {"plan": plan}), None, None)

    def snapshot_plan_s_claims(self, plan: str) -> Any:
        """Snapshot a plan's claims.

        CSI volume snapshots of every claim, after stopping the writers in quiesce mode (scaled back afterwards); waits until they are ready and prunes sets beyond keep.

        ``POST /api/kubernetes-protection/{plan}/snapshot`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/kubernetes-protection/{plan}/snapshot", {"plan": plan}), None, None)

    def run_restore_drill(self, plan: str, body: Any) -> Any:
        """Run a restore drill.

        Restores a snapshot set (sourceRun, or the latest) into an isolated namespace, runs the plan's check with the claims mounted at /restore/<claim>, keeps its output and removes the namespace. 409 without a snapshot set.

        ``POST /api/kubernetes-protection/{plan}/drill`` · requires administrator.
        Body schema: ``KubernetesRestoreRequest`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/kubernetes-protection/{plan}/drill", {"plan": plan}), None, body)

    def restore_snapshot_set(self, plan: str, body: Any) -> Any:
        """Restore a snapshot set.

        Creates the claims, same names, in targetNamespace of the same cluster (created when missing); refuses claims that exist.

        ``POST /api/kubernetes-protection/{plan}/restore`` · requires administrator.
        Body schema: ``KubernetesRestoreRequest`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/kubernetes-protection/{plan}/restore", {"plan": plan}), None, body)

    def read_kubernetes_cluster_overview(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Kubernetes cluster overview.

        Kubernetes environments only: version, nodes with capacity and readiness, namespaces and pod phases (first 2000 pods; truncated is set beyond). snapshotAt is set when an asynchronous agent answered from its last check-in.

        ``GET /api/environments/{id}/kubernetes`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes", {"id": id}), query, None)

    def read_kubernetes_access(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Kubernetes access.

        Your role in the cluster (helpdesk, operator, user or admin), where it comes from, and what you may do cluster-wide and in each namespace (read, logs, exec, operate, deploy, secrets, manage). Cluster administrators also get the settings and access entries. 403 without any access.

        ``GET /api/environments/{id}/kubernetes/access`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/access", {"id": id}), query, None)

    def give_kubernetes_access(self, id: str, body: Any) -> Any:
        """Give Kubernetes access.

        Cluster administrators only. principal is user:<id> or group:<id>; role helpdesk, operator, user or admin (admin is cluster-wide); namespaces limit the role (none: the whole cluster); expiresAt optional. problem is set when the cluster role bindings could not be updated.

        ``POST /api/environments/{id}/kubernetes/access`` · requires any role.
        Body schema: ``KubernetesAccessEntry`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/access", {"id": id}), None, body)

    def remove_kubernetes_access(self, id: str, entry: str) -> Any:
        """Remove Kubernetes access.

        Cluster administrators only.

        ``DELETE /api/environments/{id}/kubernetes/access/{entry}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/kubernetes/access/{entry}", {"id": id, "entry": entry}), None, None)

    def change_kubernetes_cluster_settings(self, id: str, body: Any) -> Any:
        """Change Kubernetes cluster settings.

        Cluster administrators only. restricted (only access entries, server permissions and administrators reach the cluster), defaultNamespaceAdminOnly, showSecrets (users and operators may read Secret values) and bindings (keep wemanageit ClusterRoles and role bindings in the cluster). version must be the current one (409 otherwise).

        ``PUT /api/environments/{id}/kubernetes/settings`` · requires any role.
        Body schema: ``KubernetesSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/settings", {"id": id}), None, body)

    def preview_kubernetes_role_bindings(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Preview Kubernetes role bindings.

        Cluster administrators only. The wemanageit:<role> ClusterRoles, the bindings of the groups impersonated requests carry (wemanageit:cluster:<role>, wemanageit:ns:<namespace>:<role>) and stale managed bindings that a sync removes.

        ``GET /api/environments/{id}/kubernetes/access/bindings`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/access/bindings", {"id": id}), query, None)

    def apply_kubernetes_role_bindings(self, id: str) -> Any:
        """Apply Kubernetes role bindings.

        Cluster administrators only. Applies the ClusterRoles and bindings with server-side apply and removes stale ones. Directly connected clusters only.

        ``POST /api/environments/{id}/kubernetes/access/sync`` · requires any role.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/access/sync", {"id": id}), None, None)

    def list_kubernetes_namespaces(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Kubernetes namespaces.

        The namespaces you may read, with phase, labels, system flag, the WeManageIt quota and container defaults, every ResourceQuota's hard limits and use, the people and groups given access to each, and what you may do there (verbs). capacity (people with a cluster-wide role) compares node allocatable CPU and memory with what quotas promise, the namespaces without a CPU and memory quota, and the overcommit limit.

        ``GET /api/environments/{id}/kubernetes/namespaces`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces", {"id": id}), query, None)

    def create_kubernetes_namespace(self, id: str, body: Any) -> Any:
        """Create a Kubernetes namespace.

        Cluster administrators only. name, labels, an optional quota (CPU, memory, CPU and memory limits, storage, pods, Services, claims) as ResourceQuota wemanageit-quota, container defaults (default requests and limits, largest per container) as LimitRange wemanageit-limits, and access for people or groups (helpdesk, operator or user) in the new namespace. 409 when it exists or its quota passes the overcommit limit.

        ``POST /api/environments/{id}/kubernetes/namespaces`` · requires any role.
        Body schema: ``KubernetesNamespaceInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces", {"id": id}), None, body)

    def delete_kubernetes_namespace(self, id: str, ns: str) -> Any:
        """Delete a Kubernetes namespace.

        Cluster administrators only, with confirm set to the namespace name. Deletes everything in it. System namespaces (default, kube-system, kube-public, kube-node-lease) are refused. Access entries lose the namespace.

        ``DELETE /api/environments/{id}/kubernetes/namespaces/{ns}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}", {"id": id, "ns": ns}), None, None)

    def set_namespace_quota_and_container_defaults(self, id: str, ns: str, body: Any) -> Any:
        """Set a namespace quota and container defaults.

        Cluster administrators only. Replaces the WeManageIt quota and container defaults; empty ones are removed. 409 when the quota passes the overcommit limit.

        ``PUT /api/environments/{id}/kubernetes/namespaces/{ns}/limits`` · requires any role.
        Body schema: ``KubernetesLimitsInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/limits", {"id": id, "ns": ns}), None, body)

    def set_who_may_use_namespace(self, id: str, ns: str, body: Any) -> Any:
        """Set who may use a namespace.

        Cluster administrators only. Replaces the namespace-limited access entries naming this namespace with one entry per person or group (helpdesk, operator or user). Cluster-wide entries are not affected.

        ``PUT /api/environments/{id}/kubernetes/namespaces/{ns}/access`` · requires any role.
        Body schema: ``KubernetesNamespaceAccess`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/access", {"id": id, "ns": ns}), None, body)

    def apply_kubernetes_manifests(self, id: str, body: Any) -> Any:
        """Apply Kubernetes manifests.

        YAML or JSON documents (List kinds are flattened, at most 200 objects and 1 MiB), or url: an https address on the public internet to read them from; namespace fills in objects without one. Where the cluster deploys from Git only, the YAML editor and URLs are refused (409) unless its code-only settings allow them. Each object needs deploy in its namespace (user role), and cluster-scoped objects, Roles, RoleBindings, quotas and limit ranges need a cluster administrator (403). The cluster's rules and the governance policies of the environment's groups are checked first (409). Applied with server-side apply as field manager wemanageit; dryRun applies with dryRun=All and changes nothing. Each change has its action (create, update, unchanged) and the object before and after as YAML, with Secret values hidden unless you may read them.

        ``POST /api/environments/{id}/kubernetes/apply`` · requires any role.
        Body schema: ``KubernetesApplyInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/apply", {"id": id}), None, body)

    def read_kubernetes_object(self, id: str, ns: str, kind: str, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Kubernetes object.

        Any namespaced kind; apiVersion is required for kinds other than the common ones. The object without server-managed fields, as JSON and YAML, and the controller managing it. Secret values are hidden (hidden) unless you may read them.

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}/objects/{kind}/{name}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/objects/{kind}/{name}", {"id": id, "ns": ns, "kind": kind, "name": name}), query, None)

    def delete_kubernetes_object(self, id: str, ns: str, kind: str, name: str) -> Any:
        """Delete a Kubernetes object.

        Needs deploy in the namespace (cluster administrators for Roles, RoleBindings, quotas and limit ranges). Objects a controller manages (Helm, Argo CD, Flux) are refused with 409 unless override=true.

        ``DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/objects/{kind}/{name}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/objects/{kind}/{name}", {"id": id, "ns": ns, "kind": kind, "name": name}), None, None)

    def create_config_map(self, id: str, ns: str, body: Any) -> Any:
        """Create a ConfigMap.

        name, data (keys of letters, digits, '-', '_' and '.'), labels and immutable. Needs deploy in the namespace. 409 when it exists or a policy refuses it.

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/configmaps`` · requires any role.
        Body schema: ``KubernetesConfigInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/configmaps", {"id": id, "ns": ns}), None, body)

    def read_config_map(self, id: str, ns: str, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a ConfigMap.

        Values, binary keys, labels, immutability, manager, resourceVersion, YAML and the workloads using it (usedBy: env for all keys as variables, key for chosen keys, files for a volume).

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}/configmaps/{name}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/configmaps/{name}", {"id": id, "ns": ns, "name": name}), query, None)

    def change_config_map(self, id: str, ns: str, name: str, body: Any) -> Any:
        """Change a ConfigMap.

        set adds or replaces keys, remove deletes them, labels replaces the labels; resourceVersion detects changes made meanwhile (409). Immutable ConfigMaps are refused, and controller-managed ones unless override=true.

        ``PATCH /api/environments/{id}/kubernetes/namespaces/{ns}/configmaps/{name}`` · requires any role.
        Body schema: ``KubernetesConfigUpdate`` in the OpenAPI contract.
        """
        return self.call("PATCH", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/configmaps/{name}", {"id": id, "ns": ns, "name": name}), None, body)

    def use_config_map_or_secret_in_workload(self, id: str, ns: str, kind: str, name: str, body: Any) -> Any:
        """Use a ConfigMap or Secret in a workload.

        kind is Deployment, StatefulSet, DaemonSet, CronJob or Job. Adds source (ConfigMap or Secret) name to the pod template as env (every key as a variable, with an optional prefix), keys (chosen keys as named variables) or files (a read-only volume at mountPath, optionally only some keys), in one container or all, which rolls the workload out. Refused (409) for controller-managed workloads unless override, and when a variable or mount path is already used.

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/attach`` · requires any role.
        Body schema: ``KubernetesAttachInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/attach", {"id": id, "ns": ns, "kind": kind, "name": name}), None, body)

    def create_secret(self, id: str, ns: str, body: Any) -> Any:
        """Create a Secret.

        Needs deploy in the namespace. type Opaque (data keys and values), kubernetes.io/basic-auth (username, password), kubernetes.io/ssh-auth (ssh-privatekey), kubernetes.io/dockerconfigjson (registry: server, username, password, email) or kubernetes.io/tls (tls: PEM certificate and key); labels and immutable. Values are base64-encoded for the cluster and never logged.

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/secrets`` · requires any role.
        Body schema: ``KubernetesConfigInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/secrets", {"id": id, "ns": ns}), None, body)

    def read_secret(self, id: str, ns: str, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Secret.

        Keys, type, labels, manager, resourceVersion and the workloads using it (env, key, files, pull). Values are included only when your role may read Secret values (cluster administrators, or users and operators when the cluster allows it); otherwise hidden is set and values are empty. Reads that return values are audited.

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}/secrets/{name}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/secrets/{name}", {"id": id, "ns": ns, "name": name}), query, None)

    def change_secret(self, id: str, ns: str, name: str, body: Any) -> Any:
        """Change a Secret.

        Needs deploy in the namespace, not the right to read it: set adds or replaces keys, remove deletes them, other keys stay as they are. resourceVersion detects changes made meanwhile (409); immutable Secrets are refused, and controller-managed ones unless override=true.

        ``PATCH /api/environments/{id}/kubernetes/namespaces/{ns}/secrets/{name}`` · requires any role.
        Body schema: ``KubernetesConfigUpdate`` in the OpenAPI contract.
        """
        return self.call("PATCH", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/secrets/{name}", {"id": id, "ns": ns, "name": name}), None, body)

    def list_ingress_classes(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List ingress classes.

        The cluster's IngressClasses with their controller, whether each is the default, and whether the cluster settings allow people below cluster administrator to use it.

        ``GET /api/environments/{id}/kubernetes/ingressclasses`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/ingressclasses", {"id": id}), query, None)

    def create_service(self, id: str, ns: str, body: Any) -> Any:
        """Create a Service.

        Needs deploy in the namespace. type ClusterIP, NodePort, LoadBalancer (selector and 1-50 ports: name, port, targetPort as a number or container port name, protocol TCP, UDP or SCTP, nodePort 30000-32767) or ExternalName (externalName). The cluster may refuse load balancers and node ports below cluster administrator, and governance policies may refuse Service types (409).

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/services`` · requires any role.
        Body schema: ``KubernetesServiceInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/services", {"id": id, "ns": ns}), None, body)

    def read_service_form(self, id: str, ns: str, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Service form.

        The Service in the shape the create and change forms take, and the controller managing it.

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}/services/{name}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/services/{name}", {"id": id, "ns": ns, "name": name}), query, None)

    def change_service(self, id: str, ns: str, name: str, body: Any) -> Any:
        """Change a Service.

        As creating, for an existing Service; controller-managed Services need override=true.

        ``PUT /api/environments/{id}/kubernetes/namespaces/{ns}/services/{name}`` · requires any role.
        Body schema: ``KubernetesServiceInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/services/{name}", {"id": id, "ns": ns, "name": name}), None, body)

    def create_ingress(self, id: str, ns: str, body: Any) -> Any:
        """Create an Ingress.

        Needs deploy in the namespace. class, routes (host, path, pathType Prefix, Exact or ImplementationSpecific, Service and port number or name), TLS (hosts and a TLS Secret), annotations and labels. Refused (409) when the cluster keeps Ingresses to administrators, does not allow the class (or the default class) in the namespace, or makes Ingress unavailable there.

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/ingresses`` · requires any role.
        Body schema: ``KubernetesIngressInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/ingresses", {"id": id, "ns": ns}), None, body)

    def read_ingress_form(self, id: str, ns: str, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an Ingress form.

        The Ingress in the shape the create and change forms take, and the controller managing it.

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}/ingresses/{name}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/ingresses/{name}", {"id": id, "ns": ns, "name": name}), query, None)

    def change_ingress(self, id: str, ns: str, name: str, body: Any) -> Any:
        """Change an Ingress.

        As creating, for an existing Ingress; controller-managed Ingresses need override=true.

        ``PUT /api/environments/{id}/kubernetes/namespaces/{ns}/ingresses/{name}`` · requires any role.
        Body schema: ``KubernetesIngressInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/ingresses/{name}", {"id": id, "ns": ns, "name": name}), None, body)

    def list_storage_classes(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List storage classes.

        Storage classes with provisioner, default, volume expansion, reclaim policy, binding mode, parameters, the access modes they support (from the cluster settings, a wemanageit.io/access-modes annotation or known provisioners; modesKnown is false for a guess), the cluster rules (enabled, maxSize, capacity) and the size every claim of the class requests. People below cluster administrator see only enabled classes.

        ``GET /api/environments/{id}/kubernetes/storageclasses`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/storageclasses", {"id": id}), query, None)

    def create_volume_claim(self, id: str, ns: str, body: Any) -> Any:
        """Create a volume claim.

        Needs deploy in the namespace. name, storageClass (the default when empty), size, accessModes and volumeMode (Filesystem or Block). Refused (409) for disabled classes, access modes the class does not support, sizes over the class maximum and claims past the class capacity times the overcommit limit.

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/claims`` · requires any role.
        Body schema: ``KubernetesClaimInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/claims", {"id": id, "ns": ns}), None, body)

    def resize_volume_claim(self, id: str, ns: str, name: str, body: Any) -> Any:
        """Resize a volume claim.

        Grows a claim to size. Refused (409) when the storage class does not allow volume expansion, for shrinking, over the class maximum or past its capacity.

        ``PUT /api/environments/{id}/kubernetes/namespaces/{ns}/claims/{name}/size`` · requires any role.
        Body schema: ``KubernetesClaimSize`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/claims/{name}/size", {"id": id, "ns": ns, "name": name}), None, body)

    def attach_volume_claim_to_workload(self, id: str, ns: str, kind: str, name: str, body: Any) -> Any:
        """Attach a volume claim to a workload.

        Mounts claim at mountPath (optionally subPath and readOnly) in one container or all, adding the volume once; the workload rolls out. Mount paths in use are refused, as are controller-managed workloads unless override.

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/claims`` · requires any role.
        Body schema: ``KubernetesMountInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/claims", {"id": id, "ns": ns, "kind": kind, "name": name}), None, body)

    def detach_volume_claim_from_workload(self, id: str, ns: str, kind: str, name: str, claim: str) -> Any:
        """Detach a volume claim from a workload.

        Removes the claim's volume and its mounts from the workload; the claim and its data stay. override=true for controller-managed workloads.

        ``DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/claims/{claim}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/claims/{claim}", {"id": id, "ns": ns, "kind": kind, "name": name, "claim": claim}), None, None)

    def list_kubernetes_applications(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Kubernetes applications.

        Deployments, StatefulSets and DaemonSets as applications, every namespace or one with namespace: stack (app.kubernetes.io/part-of), images, state and status words, ready and desired replicas, the Services selecting them, URLs from their Ingresses, the managing controller, and editable when made with the application form.

        ``GET /api/environments/{id}/kubernetes/applications`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/applications", {"id": id}), query, None)

    def create_kubernetes_application(self, id: str, ns: str, body: Any) -> Any:
        """Create a Kubernetes application.

        Needs deploy in the namespace. spec: name, kind (Deployment, StatefulSet or DaemonSet), image, replicas, stack, command and args, env (values or ConfigMap or Secret keys), envFrom (every key of a ConfigMap or Secret, with a prefix), ports, expose (ClusterIP, NodePort, LoadBalancer) as a Service, an Ingress (host, path, class, TLS), volumes (claim: a new claim of a size, class and access mode, one per replica for StatefulSets; existing claim; configmap; secret; scratch), resources, an HTTP health check, a pull Secret and labels. The objects are checked like any manifest; dryRun returns the changes without storing anything. 409 when a workload of that name exists.

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/applications`` · requires any role.
        Body schema: ``KubernetesAppInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/applications", {"id": id, "ns": ns}), None, body)

    def read_kubernetes_application(self, id: str, ns: str, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Kubernetes application.

        The application, its form (spec, when made with the form), its objects, the workload with pods and events, and its webhooks.

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}", {"id": id, "ns": ns, "name": name}), query, None)

    def change_kubernetes_application(self, id: str, ns: str, name: str, body: Any) -> Any:
        """Change a Kubernetes application.

        Applications made with the form only (409 otherwise; edit their YAML). The kind cannot change. Objects the new form no longer has are removed (removed), except volume claims, which keep their data (kept). dryRun previews.

        ``PUT /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}`` · requires any role.
        Body schema: ``KubernetesAppInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}", {"id": id, "ns": ns, "name": name}), None, body)

    def remove_kubernetes_application(self, id: str, ns: str, name: str) -> Any:
        """Remove a Kubernetes application.

        Deletes the application's objects and webhooks; volume claims only with claims=true. Controller-managed workloads need override=true.

        ``DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}", {"id": id, "ns": ns, "name": name}), None, None)

    def create_application_webhook(self, id: str, ns: str, name: str, body: Any) -> Any:
        """Create an application webhook.

        action restart (operate) or image (deploy; rolls the first container to the image a delivery names, a new tag of the same repository unless anyImage). The token is shown once; deliveries POST to /hooks/kubernetes/{id} with X-WMI-Token (or ?token=) and act with the creator's role, checked again each time. Deliveries are audited and at most one every 5 seconds.

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}/webhooks`` · requires any role.
        Body schema: ``KubernetesWebhookInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}/webhooks", {"id": id, "ns": ns, "name": name}), None, body)

    def delete_application_webhook(self, id: str, ns: str, name: str, hook: str) -> Any:
        """Delete an application webhook.

        Needs operate in the namespace.

        ``DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}/webhooks/{hook}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/applications/{name}/webhooks/{hook}", {"id": id, "ns": ns, "name": name, "hook": hook}), None, None)

    def remove_kubernetes_stack(self, id: str, ns: str, stack: str) -> Any:
        """Remove a Kubernetes stack.

        Removes every application of the stack made with the form in the namespace; volume claims only with claims=true.

        ``DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/stacks/{stack}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/stacks/{stack}", {"id": id, "ns": ns, "stack": stack}), None, None)

    def restart_or_scale_workload(self, id: str, ns: str, kind: str, name: str, action: str, body: Any) -> Any:
        """Restart or scale a workload.

        Needs operate in the namespace. action restart rolls the pods out again; scale sets replicas (0-1000; not for DaemonSets).

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/{action}`` · requires any role.
        Body schema: ``KubernetesScale`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}/{action}", {"id": id, "ns": ns, "kind": kind, "name": name, "action": action}), None, body)

    def list_helm_releases(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Helm releases.

        Every namespace, or one with namespace: each release's latest revision with status, chart, chart and app version and when it was deployed, read from Helm's release Secrets.

        ``GET /api/environments/{id}/kubernetes/helm/releases`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/helm/releases", {"id": id}), query, None)

    def read_helm_release(self, id: str, ns: str, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Helm release.

        The release with its revision history, notes, the objects in its manifest and the manifest. Values (and Secret values in the manifest) are shown only to people who may read Secret values; reads that show values are audited.

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}", {"id": id, "ns": ns, "name": name}), query, None)

    def list_helm_repositories(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Helm repositories.

        Classic chart repositories (https) and OCI registries (oci://), with their username and whether a password is stored; passwords are never returned.

        ``GET /api/kubernetes/helm/repositories`` · requires any role.
        """
        return self.call("GET", "/api/kubernetes/helm/repositories", query, None)

    def add_helm_repository(self, body: Any) -> Any:
        """Add a Helm repository.

        name, url (https://… with an index.yaml, or oci://registry/path), username and password (sealed). Plain http only for loopback addresses.

        ``POST /api/kubernetes/helm/repositories`` · requires administrator.
        Body schema: ``KubernetesHelmRepoInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/kubernetes/helm/repositories", None, body)

    def change_helm_repository(self, repo: str, body: Any) -> Any:
        """Change a Helm repository.

        An empty password keeps the stored one; version must be current (409). Clears the cached index.

        ``PUT /api/kubernetes/helm/repositories/{repo}`` · requires administrator.
        Body schema: ``KubernetesHelmRepoInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/kubernetes/helm/repositories/{repo}", {"repo": repo}), None, body)

    def remove_helm_repository(self, repo: str) -> Any:
        """Remove a Helm repository.

        Releases installed from it keep running; they can no longer be upgraded from it.

        ``DELETE /api/kubernetes/helm/repositories/{repo}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/kubernetes/helm/repositories/{repo}", {"repo": repo}), None, None)

    def search_helm_charts(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Search Helm charts.

        q matches chart names and descriptions in classic repositories (indexes are cached for ten minutes; repository limits one). Each chart at its newest version; problems name repositories that could not be read. OCI registries cannot be searched; name the chart.

        ``GET /api/kubernetes/helm/charts`` · requires any role.
        """
        return self.call("GET", "/api/kubernetes/helm/charts", query, None)

    def list_chart_versions(self, repo: str, chart: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List chart versions.

        repo is an ID or name. Versions newest first, with app version, creation and deprecation (classic) or registry tags (OCI).

        ``GET /api/kubernetes/helm/repositories/{repo}/charts/{chart}`` · requires any role.
        """
        return self.call("GET", self._path("/api/kubernetes/helm/repositories/{repo}/charts/{chart}", {"repo": repo, "chart": chart}), query, None)

    def read_chart_s_default_values(self, repo: str, chart: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a chart's default values.

        version is required. The chart's values.yaml and README.md, from its archive.

        ``GET /api/kubernetes/helm/repositories/{repo}/charts/{chart}/values`` · requires any role.
        """
        return self.call("GET", self._path("/api/kubernetes/helm/repositories/{repo}/charts/{chart}/values", {"repo": repo, "chart": chart}), query, None)

    def preview_helm_release(self, id: str, ns: str, body: Any) -> Any:
        """Preview a Helm release.

        Needs deploy in the namespace. Renders the chart (helm template) with the values and checks every object like a manifest (403, 409). source is a repository and chart with an optional version (the newest stable when empty), or git (a saved repository you may read, a folder and an optional pinned commit). Secret values in the manifest are hidden unless you may read them.

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/helm/preview`` · requires any role.
        Body schema: ``KubernetesReleaseInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/helm/preview", {"id": id, "ns": ns}), None, body)

    def install_helm_release(self, id: str, ns: str, body: Any) -> Any:
        """Install a Helm release.

        As the preview, then helm upgrade --install with the chart archive (credentials never reach helm). The source and values (sealed) are recorded. 409 when the release exists.

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases`` · requires any role.
        Body schema: ``KubernetesReleaseInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases", {"id": id, "ns": ns}), None, body)

    def upgrade_helm_release(self, id: str, ns: str, name: str, body: Any) -> Any:
        """Upgrade a Helm release.

        As installing, for an existing release; reuseValues keeps the values recorded at its last deployment from WeManageIt.

        ``PUT /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}`` · requires any role.
        Body schema: ``KubernetesReleaseInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}", {"id": id, "ns": ns, "name": name}), None, body)

    def uninstall_helm_release(self, id: str, ns: str, name: str) -> Any:
        """Uninstall a Helm release.

        Needs deploy in the namespace. helm uninstall, and the recorded source is removed.

        ``DELETE /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}", {"id": id, "ns": ns, "name": name}), None, None)

    def check_helm_release_against_its_source(self, id: str, ns: str, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Check a Helm release against its source.

        Releases WeManageIt installed only (404 otherwise). source lists objects whose rendering at the deployed version or commit differs from the deployed release; cluster lists objects changed in or missing from the cluster; newer is a newer chart version or commit for unpinned sources.

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/drift`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/drift", {"id": id, "ns": ns, "name": name}), query, None)

    def change_how_helm_release_follows_its_source(self, id: str, ns: str, name: str, body: Any) -> Any:
        """Change how a Helm release follows its source.

        follow upgrades to newer chart versions or commits; enforce re-applies the deployed version when the release drifts. Checked every 5 minutes and on webhook calls, acting with your role (you become the release's owner).

        ``PUT /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/source`` · requires any role.
        Body schema: ``KubernetesSourceUpdate`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/source", {"id": id, "ns": ns, "name": name}), None, body)

    def read_helm_release_webhook(self, id: str, ns: str, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Helm release webhook.

        Needs deploy in the namespace. The path and secret of the release's webhook: POST /hooks/kubernetes-helm/{id} with X-WMI-Token, X-Gitlab-Token or a GitHub-style X-Hub-Signature-256 checks the release at once. Audited.

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/hook`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/helm/releases/{name}/hook", {"id": id, "ns": ns, "name": name}), query, None)

    def list_git_ops_deployments(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List GitOps deployments.

        deployments: manifests from Git folders synced into the cluster (in namespaces you may read), with their repository, folder, pin, default namespace, pruning, automatic sync and self-healing, owner, last commit, check, result, log and applied objects. releases: Helm releases WeManageIt installed, with their sources.

        ``GET /api/environments/{id}/kubernetes/gitops`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/gitops", {"id": id}), query, None)

    def create_git_ops_deployment(self, id: str, body: Any) -> Any:
        """Create a GitOps deployment.

        Needs deploy in namespace (where objects without a namespace go) and read on the Git repository. Every .yaml, .yml and .json manifest in the folder (Kustomize overlays are refused) is labelled wemanageit.io/gitops=<id>, checked like any manifest and applied at once; the result or problem is returned. auto syncs when the branch moves (checked every 5 minutes); heal re-applies at every check; prune deletes objects removed from Git that this deployment made. Syncs act with your role from now on.

        ``POST /api/environments/{id}/kubernetes/gitops`` · requires any role.
        Body schema: ``KubernetesGitSyncInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/gitops", {"id": id}), None, body)

    def preview_git_ops_deployment(self, id: str, body: Any) -> Any:
        """Preview a GitOps deployment.

        What a deployment would apply and prune, as a dry run, without saving it; sync names an existing deployment to compare with.

        ``POST /api/environments/{id}/kubernetes/gitops/preview`` · requires any role.
        Body schema: ``KubernetesGitSyncInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/gitops/preview", {"id": id}), None, body)

    def change_git_ops_deployment(self, id: str, sync: str, body: Any) -> Any:
        """Change a GitOps deployment.

        As creating; also needs deploy where it deployed before. Syncs at once.

        ``PUT /api/environments/{id}/kubernetes/gitops/{sync}`` · requires any role.
        Body schema: ``KubernetesGitSyncInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/gitops/{sync}", {"id": id, "sync": sync}), None, body)

    def remove_git_ops_deployment(self, id: str, sync: str) -> Any:
        """Remove a GitOps deployment.

        Stops syncing. With prune=true also deletes the objects it applied that still carry its label.

        ``DELETE /api/environments/{id}/kubernetes/gitops/{sync}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/kubernetes/gitops/{sync}", {"id": id, "sync": sync}), None, None)

    def sync_git_ops_deployment(self, id: str, sync: str) -> Any:
        """Sync a GitOps deployment.

        Needs operate in its namespace. Applies the folder now, as the deployment's owner.

        ``POST /api/environments/{id}/kubernetes/gitops/{sync}/sync`` · requires any role.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/gitops/{sync}/sync", {"id": id, "sync": sync}), None, None)

    def read_git_ops_deployment_webhook(self, id: str, sync: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a GitOps deployment webhook.

        Needs deploy in its namespace. POST /hooks/kubernetes-git/{id} with X-WMI-Token, X-Gitlab-Token or a GitHub-style X-Hub-Signature-256 syncs it at once. Audited.

        ``GET /api/environments/{id}/kubernetes/gitops/{sync}/hook`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/gitops/{sync}/hook", {"id": id, "sync": sync}), query, None)

    def read_kubernetes_node_resources(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Kubernetes node resources.

        Nodes with readiness, cordoning, roles, conditions under pressure, taints, allocatable CPU, memory and pods, what running pods request and limit, and current usage from the Kubernetes Metrics API (metrics is metrics-server when it answered); namespaces (those you may read) with pods, requests and usage; and the cluster's Prometheus server, without its token.

        ``GET /api/environments/{id}/kubernetes/resources`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/resources", {"id": id}), query, None)

    def read_kubernetes_c_p_u_and_memory_history(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Kubernetes CPU and memory history.

        scope cluster (a cluster-wide role), node (name), namespace (name) or pod (name as namespace/pod); range 1h, 6h, 24h or 7d. CPU in cores and memory in bytes, up to 240 points, with the capacity they are measured against (allocatable, or a namespace quota). From Prometheus when the cluster has one (source prometheus), otherwise from WeManageIt's minute samples of the Metrics API, kept for 7 days (pods need Prometheus). problems explains missing data.

        ``GET /api/environments/{id}/kubernetes/metrics`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/metrics", {"id": id}), query, None)

    def connect_prometheus_to_kubernetes_cluster(self, id: str, body: Any) -> Any:
        """Connect Prometheus to a Kubernetes cluster.

        Cluster administrators only. url (http or https), an optional bearer token (sealed; empty keeps the stored one) and CA certificate. Checked with a query before saving (502 when it does not answer). An empty url removes it.

        ``PUT /api/environments/{id}/kubernetes/prometheus`` · requires any role.
        Body schema: ``KubernetesPrometheusInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/prometheus", {"id": id}), None, body)

    def list_kubernetes_workloads(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Kubernetes workloads.

        Deployments, StatefulSets, DaemonSets, Jobs (except those a CronJob started) and CronJobs across every namespace, or one with namespace. Each has a state (healthy, progressing, failing or idle) counted in health, and the application or stack it belongs to (app.kubernetes.io part-of, instance or name) grouped in apps with its worst state. Kinds the connection cannot list are named in missing.

        ``GET /api/environments/{id}/kubernetes/workloads`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/workloads", {"id": id}), query, None)

    def list_kubernetes_services(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Kubernetes Services.

        Every namespace, or one with namespace: type, cluster IP, ports, selector, external addresses (external IPs, load balancer, external name), the controller managing it and ready endpoints from EndpointSlices (null when they cannot be read).

        ``GET /api/environments/{id}/kubernetes/services`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/services", {"id": id}), query, None)

    def list_kubernetes_ingresses(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Kubernetes Ingresses.

        Every namespace, or one with namespace: class, hosts, routes (host, path, Service and port), TLS hosts and load balancer addresses.

        ``GET /api/environments/{id}/kubernetes/ingresses`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/ingresses", {"id": id}), query, None)

    def list_kubernetes_config_maps(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Kubernetes ConfigMaps.

        Every namespace, or one with namespace: key names, total size, immutability and manager. Never values.

        ``GET /api/environments/{id}/kubernetes/configmaps`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/configmaps", {"id": id}), query, None)

    def list_kubernetes_secrets(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Kubernetes Secrets.

        Every namespace, or one with namespace: type, key names, approximate decoded size, immutability and manager. Never values.

        ``GET /api/environments/{id}/kubernetes/secrets`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/secrets", {"id": id}), query, None)

    def list_kubernetes_volumes(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Kubernetes volumes.

        Persistent volume claims (every namespace, or one with namespace) with phase, requested and bound capacity, class, access modes, bound volume and the pods mounting them; and PersistentVolumes (with a namespace, those bound to it). volumesHidden is set when the connection cannot list PersistentVolumes.

        ``GET /api/environments/{id}/kubernetes/storage`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/storage", {"id": id}), query, None)

    def read_kubernetes_namespace(self, id: str, ns: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Kubernetes namespace.

        Deployments, StatefulSets and DaemonSets with desired, ready, updated and available replicas, rollout revision, images, selector, the controller managing the manifest (Helm, Argo CD, Flux) and failing conditions; pods with readiness, restarts, node, owner and waiting reason; services, ingresses and persistent volume claims. Read-only; ingresses and claims are left out when the cluster role does not grant them.

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}", {"id": id, "ns": ns}), query, None)

    def read_kubernetes_workload(self, id: str, ns: str, kind: str, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Kubernetes workload.

        kind is Deployment, StatefulSet, DaemonSet, Job or CronJob. The workload with its rollout state, the pods its selector matches (a Job's pods; a CronJob's recent Jobs, newest first, in jobs, and their pods) and its 50 most recent events.

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}", {"id": id, "ns": ns, "kind": kind, "name": name}), query, None)

    def read_kubernetes_pod(self, id: str, ns: str, pod: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Kubernetes pod.

        Node, IP, QoS class, conditions, each container's image and image ID, readiness, restarts, current and last state with reasons and exit code, requests and limits, and recent events.

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}", {"id": id, "ns": ns, "pod": pod}), query, None)

    def ask_for_pod_console(self, id: str, ns: str, pod: str, body: Any) -> Any:
        """Ask for a pod console.

        Needs exec in the namespace (operator role and above), container terminals enabled in the terminal settings and an environment that allows terminals; clusters connected through an agent are refused. container is required; shell is an absolute path (default bash, else sh); cols and rows size the terminal. Returns a single-use ticket, valid for one minute, for you on this cluster.

        ``POST /api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}/exec`` · requires any role.
        Body schema: ``KubernetesExecInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}/exec", {"id": id, "ns": ns, "pod": pod}), None, body)

    def read_through_kubernetes_a_p_i_proxy(self, id: str, path: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read through the Kubernetes API proxy.

        The Kubernetes API for kubectl and other clients, as you: path is the API path (api/v1/…, apis/…, version). Authenticate with a WeManageIt API key as a bearer token (the request protection header is not needed then). Needs a role in the cluster, role bindings kept in the cluster (409 otherwise) and a direct connection. Requests impersonate you (user wemanageit:<username>, groups for your roles); your own Authorization and Impersonate-* headers are dropped. Creates, replacements and server-side apply pass the cluster's WeManageIt rules and governance policies (403); exec, attach and port forwarding follow the terminal settings. Writes are audited as kubernetes.proxy. Responses, including watches and upgrades, are the cluster's.

        ``GET /api/environments/{id}/kubernetes/proxy/{path}`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/proxy/{path}", {"id": id, "path": path}), query, None)

    def post_through_kubernetes_a_p_i_proxy(self, id: str, path: str) -> Any:
        """Post through the Kubernetes API proxy.

        See GET; the same checks apply.

        ``POST /api/environments/{id}/kubernetes/proxy/{path}`` · requires any role.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/proxy/{path}", {"id": id, "path": path}), None, None)

    def put_through_kubernetes_a_p_i_proxy(self, id: str, path: str) -> Any:
        """Put through the Kubernetes API proxy.

        See GET; the same checks apply.

        ``PUT /api/environments/{id}/kubernetes/proxy/{path}`` · requires any role.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/proxy/{path}", {"id": id, "path": path}), None, None)

    def patch_through_kubernetes_a_p_i_proxy(self, id: str, path: str) -> Any:
        """Patch through the Kubernetes API proxy.

        See GET; the same checks apply.

        ``PATCH /api/environments/{id}/kubernetes/proxy/{path}`` · requires any role.
        """
        return self.call("PATCH", self._path("/api/environments/{id}/kubernetes/proxy/{path}", {"id": id, "path": path}), None, None)

    def delete_through_kubernetes_a_p_i_proxy(self, id: str, path: str) -> Any:
        """Delete through the Kubernetes API proxy.

        See GET; the same checks apply.

        ``DELETE /api/environments/{id}/kubernetes/proxy/{path}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/kubernetes/proxy/{path}", {"id": id, "path": path}), None, None)

    def run_kubectl_command(self, id: str, body: Any) -> Any:
        """Run a kubectl command.

        command without the leading kubectl, split like a shell (quotes, backslashes); input is what -f - reads. Runs kubectl on Core through the API proxy as you, with the same requirements, for at most 2 minutes, keeping 1 MiB of output. Available: get, describe, logs, top, explain, api-resources, api-versions, version, cluster-info, auth, events, create, apply, delete, replace, patch, label, annotate, scale, rollout, set, expose, run, autoscale, cordon, uncordon, drain, taint, exec, wait, diff, certificate. Refused (400): other credentials or servers (--kubeconfig, --context, --server, --token, --as…), local files (-f other than -, -k, --from-file, -o …-file), interactive flags (-i, -t, --attach) and following (-w, --watch, logs -f). Audited as kubernetes.kubectl.

        ``POST /api/environments/{id}/kubernetes/kubectl`` · requires any role.
        Body schema: ``KubernetesKubectlInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/kubectl", {"id": id}), None, body)

    def read_pod_security_levels(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Pod Security levels.

        For each namespace you can read: its enforce, audit and warn levels (privileged, baseline, restricted or none), its running pods, how many of them the baseline and restricted levels would refuse, and why (up to 50 pods). default is the level namespaces WeManageIt creates get.

        ``GET /api/environments/{id}/kubernetes/podsecurity`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/podsecurity", {"id": id}), query, None)

    def set_pod_security_levels(self, id: str, ns: str, body: Any) -> Any:
        """Set Pod Security levels.

        Needs manage in the namespace. Sets the pod-security.kubernetes.io labels (with -version latest); an empty level removes the label. Kubernetes keeps running pods; new ones must meet the enforce level.

        ``PUT /api/environments/{id}/kubernetes/namespaces/{ns}/podsecurity`` · requires any role.
        Body schema: ``KubernetesPodSecurityInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/podsecurity", {"id": id, "ns": ns}), None, body)

    def read_gatekeeper_s_state(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Gatekeeper's state.

        Whether Gatekeeper's ConstraintTemplate API is served, its controller and audit deployments, the running and offered version, and whether WeManageIt installed it.

        ``GET /api/environments/{id}/kubernetes/gatekeeper`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/gatekeeper", {"id": id}), query, None)

    def install_or_upgrade_gatekeeper(self, id: str) -> Any:
        """Install or upgrade Gatekeeper.

        Cluster administrators. Downloads the pinned Gatekeeper release manifest, refuses it unless its SHA-256 matches, and applies it with server-side apply, labelled as WeManageIt's. Audited.

        ``POST /api/environments/{id}/kubernetes/gatekeeper`` · requires any role.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/gatekeeper", {"id": id}), None, None)

    def remove_gatekeeper(self, id: str) -> Any:
        """Remove Gatekeeper.

        Cluster administrators. Deletes the objects WeManageIt installed, which removes every constraint. 409 while policies use the gatekeeper engine, or when WeManageIt did not install it.

        ``DELETE /api/environments/{id}/kubernetes/gatekeeper`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/kubernetes/gatekeeper", {"id": id}), None, None)

    def list_admission_policies(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List admission policies.

        Policy definitions with their state in the cluster (pending, applied, waiting, error, disabled), message, Gatekeeper violations and last application; the rule catalog; which engines the cluster offers; when policies were last reconciled.

        ``GET /api/environments/{id}/kubernetes/policies`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/policies", {"id": id}), query, None)

    def create_admission_policy(self, id: str, body: Any) -> Any:
        """Create an admission policy.

        Cluster administrators. template is require-limits, allowed-registries (params.registries), no-latest, no-privileged, required-labels (params.labels) or custom (custom: YAML of ValidatingAdmissionPolicies and bindings, or Gatekeeper ConstraintTemplates and constraints). engine vap or gatekeeper (409 when the cluster lacks it); action deny, warn or audit; namespaces limits it (otherwise all but kube-system). dryRun returns {yaml} with the objects instead. Applied at once and kept in step by the background loop.

        ``POST /api/environments/{id}/kubernetes/policies`` · requires any role.
        Body schema: ``KubernetesPolicyInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/policies", {"id": id}), None, body)

    def change_admission_policy(self, id: str, policy: str, body: Any) -> Any:
        """Change an admission policy.

        As creating; the name stays. enabled false removes it from the cluster and keeps the definition.

        ``PUT /api/environments/{id}/kubernetes/policies/{policy}`` · requires any role.
        Body schema: ``KubernetesPolicyInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/kubernetes/policies/{policy}", {"id": id, "policy": policy}), None, body)

    def delete_admission_policy(self, id: str, policy: str) -> Any:
        """Delete an admission policy.

        Cluster administrators. Removes it from WeManageIt and the cluster.

        ``DELETE /api/environments/{id}/kubernetes/policies/{policy}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/kubernetes/policies/{policy}", {"id": id, "policy": policy}), None, None)

    def reconcile_admission_policies_now(self, id: str) -> Any:
        """Reconcile admission policies now.

        Cluster administrators. Applies every enabled policy, restores objects changed in the cluster (reported in the policy's message and audited as kubernetes.policy.restore), removes ones no policy wants and reads Gatekeeper violations. The background loop does the same at the check interval.

        ``POST /api/environments/{id}/kubernetes/policies/reconcile`` · requires any role.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/policies/reconcile", {"id": id}), None, None)

    def read_cluster_s_platform_and_lifecycle(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a cluster's platform and lifecycle.

        platform is detected from the nodes (Amazon EKS, Azure AKS, Google GKE, Talos, k3s, RKE2, OpenShift or Kubernetes) with an OS image and kubelet version. For clusters connected with cloud credentials (managed), the provider's view: state, control plane version, offered upgrades and node pools; problem explains a provider error.

        ``GET /api/environments/{id}/kubernetes/lifecycle`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/lifecycle", {"id": id}), query, None)

    def upgrade_managed_cluster(self, id: str, body: Any) -> Any:
        """Upgrade a managed cluster.

        Cluster administrators, for clusters connected with cloud credentials (409 otherwise). Starts a control plane upgrade, or a node pool's when nodePool is set, at the provider (EKS UpdateClusterVersion and UpdateNodegroupVersion, AKS managed cluster and agent pool versions, GKE updateMaster and node pool update). Audited.

        ``POST /api/environments/{id}/kubernetes/lifecycle/upgrade`` · requires any role.
        Body schema: ``KubernetesUpgradeInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/lifecycle/upgrade", {"id": id}), None, body)

    def cordon_uncordon_or_drain_node(self, id: str, node: str, action: str) -> Any:
        """Cordon, uncordon or drain a node.

        Cluster administrators. action cordon or uncordon sets whether new pods are scheduled there ({ok}); drain cordons the node and evicts its pods through the Eviction API, so PodDisruptionBudgets are respected: evicted pods, blocked ones with the reason, and skipped DaemonSet and static pods.

        ``POST /api/environments/{id}/kubernetes/nodes/{node}/{action}`` · requires any role.
        """
        return self.call("POST", self._path("/api/environments/{id}/kubernetes/nodes/{node}/{action}", {"id": id, "node": node, "action": action}), None, None)

    def connect_managed_cluster(self, body: Any) -> Any:
        """Connect a managed cluster.

        auth.provider eks (region, accessKeyId, secretAccessKey), aks (tenantId, clientId, clientSecret of a service principal, subscriptionId, resourceGroup) or gke (project, location, serviceAccountJson); auth.cluster is its name at the provider. Core reads the API address and CA from the provider, stores the credentials sealed and signs in with short-lived tokens: a presigned STS request for EKS, an Entra ID token for AKS, a Google OAuth token for GKE. The connection is checked before it is kept (502 with the reason).

        ``POST /api/kubernetes/cloud`` · requires administrator.
        Body schema: ``KubernetesCloudImport`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/kubernetes/cloud", None, body)

    def read_sidero_omni_connection(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Sidero Omni connection.

        Whether Omni is connected, its address, its machine classes, and the Talos clusters WeManageIt provisioned with their state (provisioning, ready, error) and the environment each became.

        ``GET /api/kubernetes/omni`` · requires administrator.
        """
        return self.call("GET", "/api/kubernetes/omni", query, None)

    def connect_sidero_omni(self, body: Any) -> Any:
        """Connect Sidero Omni.

        endpoint is Omni's https address; key a service account key (omnictl serviceaccount create). Checked by listing machine classes (502 when refused); the key is stored sealed. Audited.

        ``PUT /api/kubernetes/omni`` · requires administrator.
        Body schema: ``KubernetesOmniConnection`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/kubernetes/omni", None, body)

    def disconnect_sidero_omni(self) -> Any:
        """Disconnect Sidero Omni.

        Forgets the address and key. Clusters stay in Omni.

        ``DELETE /api/kubernetes/omni`` · requires administrator.
        """
        return self.call("DELETE", "/api/kubernetes/omni", None, None)

    def provision_talos_cluster_with_omni(self, body: Any) -> Any:
        """Provision a Talos cluster with Omni.

        Builds an Omni cluster template (Kubernetes and Talos versions, 1, 3 or 5 control plane machines and up to 200 workers from machine classes), validates and syncs it with omnictl. The background loop watches it; when Omni reports it ready, WeManageIt fetches a service account kubeconfig and connects it as a Kubernetes environment tagged talos and omni.

        ``POST /api/kubernetes/omni/clusters`` · requires administrator.
        Body schema: ``KubernetesOmniClusterInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/kubernetes/omni/clusters", None, body)

    def check_talos_cluster_now(self, cluster: str) -> Any:
        """Check a Talos cluster now.

        Asks Omni for the cluster's state at once, and connects it when ready.

        ``POST /api/kubernetes/omni/clusters/{cluster}/check`` · requires administrator.
        """
        return self.call("POST", self._path("/api/kubernetes/omni/clusters/{cluster}/check", {"cluster": cluster}), None, None)

    def delete_talos_cluster(self, cluster: str) -> Any:
        """Delete a Talos cluster.

        Deletes the cluster template in Omni, which tears the cluster down and frees its machines, and removes its environment from WeManageIt. Audited.

        ``DELETE /api/kubernetes/omni/clusters/{cluster}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/kubernetes/omni/clusters/{cluster}", {"cluster": cluster}), None, None)

    def read_pod_container_s_logs(self, id: str, ns: str, pod: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a pod container's logs.

        container is required. The same options as container logs: tail 1–10000 lines (default 500), since, timestamps, and q with regex, ignoreCase and invert; previous=true reads the instance before the last restart. Uses the logs role from Settings.

        ``GET /api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}/logs`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}/logs", {"id": id, "ns": ns, "pod": pod}), query, None)

    def list_docker_swarms(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Docker Swarms.

        Connected Swarms with their manager servers in the order Core tries them, and the health recorded by the last check (healthy, degraded, down or unknown) with its summary and time.

        ``GET /api/swarms`` · requires any role.
        """
        return self.call("GET", "/api/swarms", query, None)

    def connect_docker_swarm(self, body: Any) -> Any:
        """Connect a Docker Swarm.

        managers are 1–7 Docker servers on the Swarm's manager nodes, tried in order. Every reachable one must be an active manager of the same Swarm, and at least one must answer so the Swarm can be identified; unreachable ones are accepted and listed in warnings. Each Swarm is connected once.

        ``POST /api/swarms`` · requires administrator.
        Body schema: ``SwarmInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/swarms", None, body)

    def read_docker_swarm(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Docker Swarm.

        The Swarm with its managers and recorded health.

        ``GET /api/swarms/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}", {"id": id}), query, None)

    def change_docker_swarm(self, id: str, body: Any) -> Any:
        """Change a Docker Swarm.

        Renames the Swarm or changes its managers; the current version is required. 409 when the managers now belong to a different Swarm.

        ``PUT /api/swarms/{id}`` · requires administrator.
        Body schema: ``SwarmInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/swarms/{id}", {"id": id}), None, body)

    def disconnect_docker_swarm(self, id: str) -> Any:
        """Disconnect a Docker Swarm.

        Forgets the Swarm and resolves its alert. Nothing changes on the Swarm itself; the manager servers stay.

        ``DELETE /api/swarms/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/swarms/{id}", {"id": id}), None, None)

    def check_swarm_s_health(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Check a Swarm's health.

        Reads the Swarm now: each manager server's reachability, node readiness and availability, manager quorum, services below their desired task count and paused updates. down when no manager answers or quorum is lost, degraded with any problem, otherwise healthy. The result is recorded, and a swarm_health alert is raised (warning when degraded, critical when down) or resolved.

        ``GET /api/swarms/{id}/health`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/health", {"id": id}), query, None)

    def read_swarm_join_commands(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Swarm join commands.

        docker swarm join commands for a new worker and a new manager, with the join tokens and a manager address. The tokens are secrets; every read is audited.

        ``GET /api/swarms/{id}/join`` · requires administrator.
        """
        return self.call("GET", self._path("/api/swarms/{id}/join", {"id": id}), query, None)

    def list_swarm_nodes(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Swarm nodes.

        Managers first, then workers by hostname: role, availability, state with its message, address, leader and manager reachability, engine version, platform, CPUs, memory and labels. via marks the node Core is connected through.

        ``GET /api/swarms/{id}/nodes`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/nodes", {"id": id}), query, None)

    def inspect_swarm_node(self, id: str, node: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Inspect a Swarm node.

        Docker's raw node inspection, by ID or hostname.

        ``GET /api/swarms/{id}/nodes/{node}`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/nodes/{node}", {"id": id, "node": node}), query, None)

    def change_swarm_node(self, id: str, node: str, body: Any) -> Any:
        """Change a Swarm node.

        availability active, pause or drain (drain moves its tasks elsewhere); role worker or manager (promote or demote); labels replace the node's labels, used by placement constraints. Empty fields keep their value. The manager Core is connected through cannot demote itself.

        ``PUT /api/swarms/{id}/nodes/{node}`` · requires administrator.
        Body schema: ``SwarmNodeInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/swarms/{id}/nodes/{node}", {"id": id, "node": node}), None, body)

    def remove_swarm_node(self, id: str, node: str) -> Any:
        """Remove a Swarm node.

        Removes a node that has left the Swarm. A node that is still up needs force=1; managers must be demoted first.

        ``DELETE /api/swarms/{id}/nodes/{node}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/swarms/{id}/nodes/{node}", {"id": id, "node": node}), None, None)

    def list_swarm_services(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Swarm services.

        Every service with its image, mode (replicated, global, replicated-job, global-job) and replicas, Docker's running, desired and completed task counts, published ports, labels, the stack it belongs to, update state, and whether it can be rolled back. stack=<name> keeps one stack's services.

        ``GET /api/swarms/{id}/services`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/services", {"id": id}), query, None)

    def create_swarm_service(self, id: str, body: Any) -> Any:
        """Create a Swarm service.

        name, image and mode with replicas; command, args, env, workdir, user, service and container labels; ports (target, published, protocol tcp/udp/sctp, mode ingress or host); networks with aliases; mounts (volume, bind, tmpfs or cluster); configs and secrets by name as files (target, uid, gid, octal mode); placement (constraints such as node.role==worker, spread preferences, maxReplicas per node); resources (cpuLimit and cpuReservation in CPUs, memoryLimit and memoryReservation in bytes, pidsLimit); restart, update and rollback policies (durations such as 10s). Registry credentials for the manager server apply to the image. Security restrictions of every manager server apply: bind mounts, the host network, added capabilities, sysctls and unconfined profiles can be refused (403).

        ``POST /api/swarms/{id}/services`` · requires administrator.
        Body schema: ``SwarmServiceInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/swarms/{id}/services", {"id": id}), None, body)

    def read_swarm_service(self, id: str, service: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Swarm service.

        The service row, its definition as the form reads it (input; environment values masked for people who are not administrators) and its tasks, current first.

        ``GET /api/swarms/{id}/services/{service}`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/services/{service}", {"id": id, "service": service}), query, None)

    def change_swarm_service(self, id: str, service: str, body: Any) -> Any:
        """Change a Swarm service.

        The same fields as create, with the version read. Settings the form does not cover (health checks, DNS, extra hosts and others) are kept; masked environment values keep their current value. 409 when the service changed since it was read. Docker rolls the change out with the update policy.

        ``PUT /api/swarms/{id}/services/{service}`` · requires administrator.
        Body schema: ``SwarmServiceInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/swarms/{id}/services/{service}", {"id": id, "service": service}), None, body)

    def remove_swarm_service(self, id: str, service: str) -> Any:
        """Remove a Swarm service.

        Removes the service and its tasks.

        ``DELETE /api/swarms/{id}/services/{service}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/swarms/{id}/services/{service}", {"id": id, "service": service}), None, None)

    def inspect_swarm_service(self, id: str, service: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Inspect a Swarm service.

        Docker's raw service object, with its previous definition; environment values are masked for people who are not administrators.

        ``GET /api/swarms/{id}/services/{service}/inspect`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/services/{service}/inspect", {"id": id, "service": service}), query, None)

    def read_and_search_service_s_logs(self, id: str, service: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read and search a service's logs.

        docker service logs across all its tasks, each line prefixed with its task (service.slot@node). The same options as container logs: tail 1–10000 lines (default 500), since, until, timestamps, stream, and q with regex, ignoreCase and invert. Uses the logs role from Settings. 409 for services whose log driver Docker cannot read back.

        ``GET /api/swarms/{id}/services/{service}/logs`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/services/{service}/logs", {"id": id, "service": service}), query, None)

    def scale_swarm_service(self, id: str, service: str, body: Any) -> Any:
        """Scale a Swarm service.

        Sets a replicated service's replicas (0–1000). 409 for global services and jobs.

        ``POST /api/swarms/{id}/services/{service}/scale`` · requires operator or administrator.
        Body schema: ``SwarmScale`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/swarms/{id}/services/{service}/scale", {"id": id, "service": service}), None, body)

    def restart_swarm_service(self, id: str, service: str) -> Any:
        """Restart a Swarm service.

        Replaces every task with the same definition, as docker service update --force does, following the update policy.

        ``POST /api/swarms/{id}/services/{service}/restart`` · requires operator or administrator.
        """
        return self.call("POST", self._path("/api/swarms/{id}/services/{service}/restart", {"id": id, "service": service}), None, None)

    def roll_back_swarm_service(self, id: str, service: str) -> Any:
        """Roll back a Swarm service.

        Returns to the definition before the last update, following the rollback policy. 409 when there is none.

        ``POST /api/swarms/{id}/services/{service}/rollback`` · requires operator or administrator.
        """
        return self.call("POST", self._path("/api/swarms/{id}/services/{service}/rollback", {"id": id, "service": service}), None, None)

    def list_swarm_tasks(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Swarm tasks.

        Tasks of every service (or service=<name or ID>) with their service, slot, node, desired and current state, message, error, container and exit code, and counts of current and desired states across them. state=<state> keeps one current state; state=current keeps tasks not being shut down.

        ``GET /api/swarms/{id}/tasks`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/tasks", {"id": id}), query, None)

    def deploy_container_as_swarm_service(self, id: str, body: Any) -> Any:
        """Deploy a container as a Swarm service.

        Deploys a container deployment as a service: a container's settings on a server (environmentId and container, by ID or name) or a container definition as the container editor saves it (deployment). Image, command, environment, labels, ports (through the routing mesh), mounts, restart policy, and memory, CPU and process limits, working directory, user and entrypoint from docker run options carry over; name, replicas and networks (overlay networks to join instead of the container's network) can be set. skipped lists what could not be carried over. preview=true converts without creating; 200.

        ``POST /api/swarms/{id}/services/from-container`` · requires administrator.
        Body schema: ``SwarmFromContainer`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/swarms/{id}/services/from-container", {"id": id}), None, body)

    def list_swarm_stacks(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Swarm stacks.

        Stacks found by Docker's com.docker.stack.namespace label on services, networks, configs and secrets, with their service and task counts, plus stacks whose definition WeManageIt keeps (saved), with who deployed them last, when and the execution.

        ``GET /api/swarms/{id}/stacks`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/stacks", {"id": id}), query, None)

    def deploy_swarm_stack(self, id: str, body: Any) -> Any:
        """Deploy a Swarm stack.

        Saves the Compose definition (variables sealed) and runs docker stack deploy through the first reachable manager server: directly for local-socket and TLS servers, through a loopback proxy for agent-managed ones. variables are interpolated into the file (masked values keep the saved ones); prune removes services no longer in the file; resolveImage is always (default), changed or never. Registry credentials for the manager server are passed with --with-registry-auth. Security restrictions of every manager server are checked against the file (403) before queueing and again when it runs.

        ``POST /api/swarms/{id}/stacks`` · requires administrator.
        Body schema: ``SwarmStackInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/swarms/{id}/stacks", {"id": id}), None, body)

    def read_swarm_stack(self, id: str, stack: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Swarm stack.

        The stack's services, their tasks, networks, configs and secrets; administrators also get the saved definition with variable values masked.

        ``GET /api/swarms/{id}/stacks/{stack}`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/stacks/{stack}", {"id": id, "stack": stack}), query, None)

    def remove_swarm_stack(self, id: str, stack: str) -> Any:
        """Remove a Swarm stack.

        Removes the stack's services, then its networks, configs and secrets, as docker stack rm does, and forgets the saved definition. failed lists what Docker refused, such as a network still in use while tasks stop.

        ``DELETE /api/swarms/{id}/stacks/{stack}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/swarms/{id}/stacks/{stack}", {"id": id, "stack": stack}), None, None)

    def list_swarm_configs(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Swarm configs.

        Every config with its labels, template driver, stack, the name its versions share (base) and the services that use it, versions of one config together, newest first.

        ``GET /api/swarms/{id}/configs`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/configs", {"id": id}), query, None)

    def create_swarm_config(self, id: str, body: Any) -> Any:
        """Create a Swarm config.

        name, data (text, up to 500 KiB), labels and an optional template driver (templating, such as golang, which renders the file per task).

        ``POST /api/swarms/{id}/configs`` · requires administrator.
        Body schema: ``SwarmConfigInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/swarms/{id}/configs", {"id": id}), None, body)

    def read_swarm_config(self, id: str, object: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Swarm config.

        The config with its content (data, when it is text; binary is set otherwise) and the services that use it.

        ``GET /api/swarms/{id}/configs/{object}`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/configs/{object}", {"id": id, "object": object}), query, None)

    def change_swarm_config_s_labels(self, id: str, object: str, body: Any) -> Any:
        """Change a Swarm config's labels.

        Swarm configs are immutable except their labels. The stack and rotation labels are kept. version, when given, must match.

        ``PUT /api/swarms/{id}/configs/{object}`` · requires administrator.
        Body schema: ``SwarmLabels`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/swarms/{id}/configs/{object}", {"id": id, "object": object}), None, body)

    def remove_swarm_config(self, id: str, object: str) -> Any:
        """Remove a Swarm config.

        409 while a service uses it.

        ``DELETE /api/swarms/{id}/configs/{object}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/swarms/{id}/configs/{object}", {"id": id, "object": object}), None, None)

    def rotate_swarm_config(self, id: str, object: str, body: Any) -> Any:
        """Rotate a Swarm config.

        Creates the next version (<base>.v<n>, labelled with its base and kept in its stack) with new data, then moves every service using the old version onto it, each rolling out with its update policy. removeOld removes the old version once every service moved; otherwise it is kept for rollback. failed lists services Docker refused to update.

        ``POST /api/swarms/{id}/configs/{object}/rotate`` · requires administrator.
        Body schema: ``SwarmRotate`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/swarms/{id}/configs/{object}/rotate", {"id": id, "object": object}), None, body)

    def list_swarm_secrets(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Swarm secrets.

        Every secret with its labels, template driver, external driver, stack, the name its versions share (base) and the services that use it, versions of one secret together, newest first. Secret data is never returned.

        ``GET /api/swarms/{id}/secrets`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/secrets", {"id": id}), query, None)

    def create_swarm_secret(self, id: str, body: Any) -> Any:
        """Create a Swarm secret.

        name, data (text, up to 500 KiB), labels and an optional template driver (templating, such as golang, which renders the file per task). driver and driverOptions keep the secret in an external secret store plugin instead of data.

        ``POST /api/swarms/{id}/secrets`` · requires administrator.
        Body schema: ``SwarmSecretInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/swarms/{id}/secrets", {"id": id}), None, body)

    def read_swarm_secret(self, id: str, object: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Swarm secret.

        The secret's labels, drivers and the services that use it; its data is never returned.

        ``GET /api/swarms/{id}/secrets/{object}`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/secrets/{object}", {"id": id, "object": object}), query, None)

    def change_swarm_secret_s_labels(self, id: str, object: str, body: Any) -> Any:
        """Change a Swarm secret's labels.

        Swarm secrets are immutable except their labels. The stack and rotation labels are kept. version, when given, must match.

        ``PUT /api/swarms/{id}/secrets/{object}`` · requires administrator.
        Body schema: ``SwarmLabels`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/swarms/{id}/secrets/{object}", {"id": id, "object": object}), None, body)

    def remove_swarm_secret(self, id: str, object: str) -> Any:
        """Remove a Swarm secret.

        409 while a service uses it.

        ``DELETE /api/swarms/{id}/secrets/{object}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/swarms/{id}/secrets/{object}", {"id": id, "object": object}), None, None)

    def rotate_swarm_secret(self, id: str, object: str, body: Any) -> Any:
        """Rotate a Swarm secret.

        Creates the next version (<base>.v<n>, labelled with its base and kept in its stack) with new data, then moves every service using the old version onto it, each rolling out with its update policy. removeOld removes the old version once every service moved; otherwise it is kept for rollback. failed lists services Docker refused to update. Secrets kept by an external driver are rotated in their store (409).

        ``POST /api/swarms/{id}/secrets/{object}/rotate`` · requires administrator.
        Body schema: ``SwarmRotate`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/swarms/{id}/secrets/{object}/rotate", {"id": id, "object": object}), None, body)

    def list_swarm_networks(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Swarm networks.

        Swarm-scoped networks (overlay networks and the ingress network first) with driver, attachable, internal and encrypted flags, subnets, labels, options, stack and the services attached; services publishing through the routing mesh count as using ingress.

        ``GET /api/swarms/{id}/networks`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/networks", {"id": id}), query, None)

    def create_overlay_network(self, id: str, body: Any) -> Any:
        """Create an overlay network.

        driver defaults to overlay. attachable lets standalone containers join; internal cuts it off from outside; encrypted encrypts traffic between nodes (IPsec). subnets take CIDR subnets with an optional gateway inside them.

        ``POST /api/swarms/{id}/networks`` · requires administrator.
        Body schema: ``SwarmNetworkInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/swarms/{id}/networks", {"id": id}), None, body)

    def inspect_swarm_network(self, id: str, network: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Inspect a Swarm network.

        Docker's raw network inspection, by ID or name.

        ``GET /api/swarms/{id}/networks/{network}`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/networks/{network}", {"id": id, "network": network}), query, None)

    def remove_swarm_network(self, id: str, network: str) -> Any:
        """Remove a Swarm network.

        409 while services use it. The ingress network and the manager's local networks are not removed from here (400).

        ``DELETE /api/swarms/{id}/networks/{network}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/swarms/{id}/networks/{network}", {"id": id, "network": network}), None, None)

    def list_swarm_volumes(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Swarm volumes.

        cluster: CSI cluster volumes with driver, group, access mode (scope single or multi; sharing none, readonly, onewriter or all), availability, capacity range and capacity, the nodes they are published to with state, labels and the services that mount them. local: named local volumes services mount, which exist separately on each node running a task. supported is false when the manager's Docker is older than API 1.42 (Docker 23).

        ``GET /api/swarms/{id}/volumes`` · requires any role.
        """
        return self.call("GET", self._path("/api/swarms/{id}/volumes", {"id": id}), query, None)

    def create_cluster_volume(self, id: str, body: Any) -> Any:
        """Create a cluster volume.

        A CSI cluster volume: name, driver (the CSI plugin installed on the nodes), group, scope, sharing, availability, requiredBytes and limitBytes, driver options and labels. 409 on managers older than Docker 23.

        ``POST /api/swarms/{id}/volumes`` · requires administrator.
        Body schema: ``SwarmVolumeInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/swarms/{id}/volumes", {"id": id}), None, body)

    def change_cluster_volume_s_availability(self, id: str, volume: str, body: Any) -> Any:
        """Change a cluster volume's availability.

        active, pause (no new tasks) or drain (tasks moved off, so it can be removed); the only setting Docker lets change.

        ``PUT /api/swarms/{id}/volumes/{volume}`` · requires administrator.
        Body schema: ``SwarmVolumeAvailability`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/swarms/{id}/volumes/{volume}", {"id": id, "volume": volume}), None, body)

    def remove_cluster_volume(self, id: str, volume: str) -> Any:
        """Remove a cluster volume.

        Drain it first; force=1 removes it anyway. Local volumes are managed on their servers.

        ``DELETE /api/swarms/{id}/volumes/{volume}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/swarms/{id}/volumes/{volume}", {"id": id, "volume": volume}), None, None)

    def list_kubeconfig_contexts(self, body: Any) -> Any:
        """List kubeconfig contexts.

        Parses a kubeconfig and reports each context's cluster, server and authentication, with the reason a context cannot be imported (exec plugins, file paths, disabled verification).

        ``POST /api/kubeconfig/contexts`` · requires administrator.
        Body schema: ``KubeconfigInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/kubeconfig/contexts", None, body)

    def import_kubeconfig_context(self, body: Any) -> Any:
        """Import a kubeconfig context.

        Creates a Kubernetes environment from one context (default: the current context) after the cluster answers with its credentials. Credentials are stored encrypted; the kubeconfig itself is not kept.

        ``POST /api/kubeconfig/import`` · requires administrator.
        Body schema: ``KubeconfigImport`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/kubeconfig/import", None, body)

    def read_engine_host_details(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read engine host details.

        Hostname, OS/kernel, CPU/RAM, engine version, storage and logging drivers, root directory, plugins and host-management status. Answered from Core's cache of the Server's state (docs/CACHE.md): X-WMI-State-Source (cache, live or direct), X-WMI-State-At and X-WMI-State-Age (seconds) say how old it is, and X-WMI-State-Error the last refresh's error; 503 with Retry-After while a first read of an unreachable Server is pending.

        ``GET /api/environments/{id}/host`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/host", {"id": id}), query, None)

    def enable_or_disable_host_management(self, id: str, body: Any) -> Any:
        """Enable or disable host management.

        Agent-managed servers only; disabled by default. The agent must also run with -host-root.

        ``PUT /api/environments/{id}/host/settings`` · requires administrator.
        Body schema: ``HostSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/host/settings", {"id": id}), None, body)

    def list_host_p_c_i_devices(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List host PCI devices.

        Requires enabled host management.

        ``GET /api/environments/{id}/host/devices`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/host/devices", {"id": id}), query, None)

    def read_marketplace(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Marketplace.

        Plugins that can be installed (offers: the newest version of each, with the manifest to review and its digest), installed plugins, catalogs, categories (id, label, definition, the rail heading as group, and deprecated with its replacement; a plugin whose category is not listed is shown as other), and notes: why official plugins are missing, or a plugin a catalog offers under an ID another source already provides. Every installation has the official catalog (official, tier official), published by WeHostIt and read with a token; it is fetched when it is more than six hours old. Other catalogs carry their tier (community or private).

        ``GET /api/marketplace`` · requires administrator.
        """
        return self.call("GET", "/api/marketplace", query, None)

    def list_plugin_catalogs(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List plugin catalogs.

        The official catalog first, then catalogs added by administrators, with when each was last fetched and the last error. Read tokens are never returned.

        ``GET /api/marketplace/catalogs`` · requires administrator.
        """
        return self.call("GET", "/api/marketplace/catalogs", query, None)

    def add_plugin_catalog(self, body: Any) -> Any:
        """Add a plugin catalog.

        url is the index.json address (https, or http to this machine); its ed25519 signature is read from url + .sig and checked against publicKey (ed25519: and base64) before the catalog is saved. tier is community (default) or private for your organization's own catalog. token and tokenType set an optional read token, as for PUT .../token. The official catalog's name and address are refused. Audited.

        ``POST /api/marketplace/catalogs`` · requires administrator.
        Body schema: ``PluginCatalogInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/marketplace/catalogs", None, body)

    def remove_plugin_catalog(self, id: str) -> Any:
        """Remove a plugin catalog.

        Installed plugins from it stay installed. The official catalog cannot be removed. Audited.

        ``DELETE /api/marketplace/catalogs/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/marketplace/catalogs/{id}", {"id": id}), None, None)

    def set_plugin_catalog_s_read_token(self, id: str, body: Any) -> Any:
        """Set a plugin catalog's read token.

        Sets or (with an empty token) clears the token sent when reading a catalog behind authentication, such as the official catalog in WeHostIt's GitLab package registry. tokenType is deploy (Deploy-Token header, the default), private (PRIVATE-TOKEN, for GitLab personal, project or group access tokens) or bearer. The token is encrypted, never returned (tokenSaved says one is saved) and only sent to the catalog's own host. The catalog is then fetched again; 400 when that fails, with the token kept. Audited.

        ``PUT /api/marketplace/catalogs/{id}/token`` · requires administrator.
        Body schema: ``PluginTokenInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/marketplace/catalogs/{id}/token", {"id": id}), None, body)

    def refresh_plugin_catalog(self, id: str) -> Any:
        """Refresh a plugin catalog.

        Fetches and verifies the index again. On failure the last verified index is kept and the error recorded.

        ``POST /api/marketplace/catalogs/{id}/refresh`` · requires administrator.
        """
        return self.call("POST", self._path("/api/marketplace/catalogs/{id}/refresh", {"id": id}), None, None)

    def upload_plugin_bundle(self, body: Any) -> Any:
        """Upload a plugin bundle.

        The body is a .wmip bundle (gzipped tar, at most 5 MiB). It is checked and staged for review for a day; install it with source upload:<id>. Official plugin IDs are refused.

        ``POST /api/plugins/uploads`` · requires administrator.
        Body schema: ``PluginBundle`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/plugins/uploads", None, body)

    def install_or_update_plugin(self, body: Any) -> Any:
        """Install or update a plugin.

        Queues plugin.install for the offer reviewed: source (a catalog ID, or upload:<id>), id, version and the manifest digest the review showed. 409 when the offer changed since. The execution downloads the bundle, checks its sha256 against the signed catalog and its manifest against the digest, then installs it; an update keeps the connection.

        ``POST /api/plugins/install`` · requires administrator.
        Body schema: ``PluginInstallInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/plugins/install", None, body)

    def list_installed_plugins(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List installed plugins.

        Each with its manifest (page, handlers, connection fields), source and tier. Secret connection values are never returned: saved names the secret fields with a value; configured says every required field has one.

        ``GET /api/plugins`` · requires administrator.
        """
        return self.call("GET", "/api/plugins", query, None)

    def list_integrations_waiting_for_their_plugin(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List integrations waiting for their plugin.

        Integrations an earlier WeManageIt had built in and that are official plugins now, such as Proxmox Backup Server and Pangolin, whose kept tables still hold rows: how many, whether the plugin is installed and how many connections it has. Installing the plugin carries the rows over; nothing is deleted.

        ``GET /api/plugins/legacy`` · requires administrator.
        """
        return self.call("GET", "/api/plugins/legacy", query, None)

    def read_installed_plugin(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an installed plugin.

        As in the list. 404 when it is not installed.

        ``GET /api/plugins/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/plugins/{id}", {"id": id}), query, None)

    def uninstall_plugin(self, id: str) -> Any:
        """Uninstall a plugin.

        Removes the plugin, its page and its saved connection. Nothing it changed in other systems is undone. Audited.

        ``DELETE /api/plugins/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/plugins/{id}", {"id": id}), None, None)

    def save_plugin_s_connection(self, id: str, body: Any) -> Any:
        """Save a plugin's connection.

        values are the manifest's connection fields; a blank secret keeps the saved one. Encrypted at rest. revision must be current (409 otherwise). Clears the last test. Audited.

        ``PUT /api/plugins/{id}/connection`` · requires administrator.
        Body schema: ``PluginConnectionInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/plugins/{id}/connection", {"id": id}), None, body)

    def choose_where_plugin_appears(self, id: str, body: Any) -> Any:
        """Choose where a plugin appears.

        Where the plugin's page appears besides Integrations, which lists every plugin: area is a workspace area id, or integrations for Integrations only. The plugin's own suggestion (manifest area, plugin API 9) is kept as following it, so an update that changes the suggestion is followed. 400 for a plugin without a page. Answers the plugin with area, areaChosen and suggestedArea. Audited as plugin.area with the area before and after.

        ``PUT /api/plugins/{id}/area`` · requires administrator.
        Body schema: ``PluginAreaInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/plugins/{id}/area", {"id": id}), None, body)

    def test_plugin_s_connection(self, id: str) -> Any:
        """Test a plugin's connection.

        Runs the manifest's test handler and records the outcome.

        ``POST /api/plugins/{id}/connection/test`` · requires administrator.
        """
        return self.call("POST", self._path("/api/plugins/{id}/connection/test", {"id": id}), None, None)

    def call_plugin_handler(self, id: str, handler: str, body: Any) -> Any:
        """Call a plugin handler.

        Runs the handler in Deno with no environment, read access to the plugin's own files only and network access to the hosts its manifest declares. Reads time out after 30 seconds, writes after 2 minutes. A handler's own failure is returned as error with the end of its logs; 409 when the plugin is not connected. Write handlers are audited with their outcome. API 4: a result {file: {name, type, base64 or text}} (bytes from a Uint8Array) is checked: up to 5 MiB, a name without paths, and types a browser could run as a page sent as application/octet-stream; every call returning a file is audited.

        ``POST /api/plugins/{id}/call/{handler}`` · requires administrator.
        Body schema: ``PluginCallInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/plugins/{id}/call/{handler}", {"id": id, "handler": handler}), None, body)

    def list_what_plugins_add_outside_their_pages(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List what plugins add outside their pages.

        Container panels, Identity & Access tabs, Procedure steps, Resource Sync tables, containment and alert types that installed API 3 plugins add, and the Flow steps (with their inputs and outputs) and events (with their fields and alert level) of API 4 plugins, with each plugin's configured connections. Others than administrators see container panels only.

        ``GET /api/plugins/contributions`` · requires any role.
        """
        return self.call("GET", "/api/plugins/contributions", query, None)

    def list_plugin_s_connections(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a plugin's connections.

        For a plugin with several named connections (connection.multiple). Secret values are never returned: saved names the secret fields that have one.

        ``GET /api/plugins/{id}/connections`` · requires administrator.
        """
        return self.call("GET", self._path("/api/plugins/{id}/connections", {"id": id}), query, None)

    def add_plugin_connection(self, id: str, body: Any) -> Any:
        """Add a plugin connection.

        name is unique for the plugin. values are the manifest's connection fields. Audited.

        ``POST /api/plugins/{id}/connections`` · requires administrator.
        Body schema: ``PluginNamedConnectionInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/plugins/{id}/connections", {"id": id}), None, body)

    def change_plugin_connection(self, id: str, conn: str, body: Any) -> Any:
        """Change a plugin connection.

        Current revision required; a blank secret keeps the saved one. Clears the last test. Audited.

        ``PUT /api/plugins/{id}/connections/{conn}`` · requires administrator.
        Body schema: ``PluginNamedConnectionInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/plugins/{id}/connections/{conn}", {"id": id, "conn": conn}), None, body)

    def remove_plugin_connection(self, id: str, conn: str) -> Any:
        """Remove a plugin connection.

        Nothing changes in the service it reached. Audited.

        ``DELETE /api/plugins/{id}/connections/{conn}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/plugins/{id}/connections/{conn}", {"id": id, "conn": conn}), None, None)

    def test_plugin_connection(self, id: str, conn: str) -> Any:
        """Test a plugin connection.

        Runs the manifest's test handler for this connection and records the outcome.

        ``POST /api/plugins/{id}/connections/{conn}/test`` · requires administrator.
        """
        return self.call("POST", self._path("/api/plugins/{id}/connections/{conn}/test", {"id": id, "conn": conn}), None, None)

    def list_plugin_s_schedule_runs(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a plugin's schedule runs.

        Each schedule's last run per connection: when, and whether it failed.

        ``GET /api/plugins/{id}/schedules`` · requires administrator.
        """
        return self.call("GET", self._path("/api/plugins/{id}/schedules", {"id": id}), query, None)

    def list_plugin_s_event_sources(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a plugin's event sources.

        API 4: each polling or webhook source per connection, with its last run, error, event count and, for webhooks, the public address, how requests are verified, whether a secret is set and how many were rejected. Secrets are never returned.

        ``GET /api/plugins/{id}/sources`` · requires administrator.
        """
        return self.call("GET", self._path("/api/plugins/{id}/sources", {"id": id}), query, None)

    def make_plugin_webhook_secret(self, id: str, source: str, body: Any) -> Any:
        """Make a plugin webhook secret.

        API 4: replaces the webhook source's secret for the connection at once and returns it once, with the address to give the service. Until a secret exists the address answers 404. Needs a recent sign-in. Audited as plugin.webhook.secret.

        ``POST /api/plugins/{id}/sources/{source}/secret`` · requires administrator.
        Body schema: ``PluginSecretInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/plugins/{id}/sources/{source}/secret", {"id": id, "source": source}), None, body)

    def list_plugin_s_events(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a plugin's events.

        API 4: the latest events its sources reported (limit, default 50, up to 200), with what Core did: alerts raised or resolved and triggers started. Events are kept 30 days; each is also in Activity as plugin.event.

        ``GET /api/plugins/{id}/events`` · requires administrator.
        """
        return self.call("GET", self._path("/api/plugins/{id}/events", {"id": id}), query, None)

    def read_plugin_icon(self, id: str, path: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a plugin icon.

        Plugin API 7: an .svg icon from the plugin's bundle, checked safe to draw (shapes only, no scripts or outside references) and served as an image with a sandboxing Content-Security-Policy.

        ``GET /api/plugins/{id}/icons/{path}`` · requires any role.
        """
        return self.call("GET", self._path("/api/plugins/{id}/icons/{path}", {"id": id, "path": path}), query, None)

    def list_plugin_s_connections_for_nodes(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a plugin's connections for nodes.

        Plugin API 7: the plugin's connections a Flow in workspaceId may use as a node credential: id, name and the connection's own workspace (empty for an instance connection). Values are never returned.

        ``GET /api/plugins/{id}/node-connections`` · requires any role.
        """
        return self.call("GET", self._path("/api/plugins/{id}/node-connections", {"id": id}), query, None)

    def draw_plugin_s_identity_access_tab(self, id: str, body: Any) -> Any:
        """Draw a plugin's Identity & Access tab.

        Runs the tab's view handler for the chosen connection; the result holds blocks.

        ``POST /api/plugins/{id}/identity-tab`` · requires administrator.
        Body schema: ``PluginPanelInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/plugins/{id}/identity-tab", {"id": id}), None, body)

    def draw_plugin_s_container_panel(self, id: str, plugin: str, body: Any) -> Any:
        """Draw a plugin's container panel.

        Anyone who may read the server's containers may read it. args name the container (container, project, service); environmentId is added. The panel's actions are handler calls, which need an administrator.

        ``POST /api/environments/{id}/plugin-panels/{plugin}`` · requires any role.
        Body schema: ``PluginPanelInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/plugin-panels/{plugin}", {"id": id, "plugin": plugin}), None, body)

    def relay_plugin_request_through_agent(self, body: Any) -> Any:
        """Relay a plugin request through an agent.

        For running plugin handlers only: needs the call's wmip_ token. url must be on a host the plugin's manifest relays through an agent (egress "host via {field}"); the server chosen in that field makes the request, without following redirects. body is base64, at most 2 MiB; the response body is at most 8 MiB. 502 when the agent cannot relay, such as one started without -plugin-relay.

        ``POST /api/plugin-runtime/relay`` · requires administrator.
        Body schema: ``PluginRelayInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/plugin-runtime/relay", None, body)

    def list_workspaces_plugin_is_enabled_for(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List the workspaces a plugin is enabled for.

        API 6: instance administrators only. Each workspace whose administrators may keep their own connections of the plugin, whether those may name private networks, who enabled it and how many connections it has.

        ``GET /api/plugins/{id}/workspaces`` · requires administrator.
        """
        return self.call("GET", self._path("/api/plugins/{id}/workspaces", {"id": id}), query, None)

    def enable_plugin_for_workspace(self, id: str, ws: str, body: Any) -> Any:
        """Enable a plugin for a workspace.

        API 6, plugins with several connections: the workspace's administrators may then add, change, test and remove its own connections, and its members call them by their own role there (operator for reads and writes marked workspaceRole operator, admin for other writes, step-up and approval handlers). privateNetworks lets those connections name hosts on private networks; this machine never. Instance administrators acting as themselves only; needs a recent sign-in. Audited as plugin.workspace.enable.

        ``PUT /api/plugins/{id}/workspaces/{ws}`` · requires administrator.
        Body schema: ``PluginWorkspaceInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/plugins/{id}/workspaces/{ws}", {"id": id, "ws": ws}), None, body)

    def disable_plugin_for_workspace(self, id: str, ws: str) -> Any:
        """Disable a plugin for a workspace.

        API 6: the workspace's connections are kept but hidden from everyone but instance administrators, their schedules stop and the inventory stops collecting them. Audited.

        ``DELETE /api/plugins/{id}/workspaces/{ws}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/plugins/{id}/workspaces/{ws}", {"id": id, "ws": ws}), None, None)

    def list_connection_s_scopes(self, id: str, conn: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a connection's scopes.

        API 6 (connection.scopes): the parts of a connection, such as UniFi sites, with the workspace each is bound to. Instance administrators and members of the connection's workspace see all; others the scopes bound to workspaces where they may call it.

        ``GET /api/plugins/{id}/connections/{conn}/scopes`` · requires any role.
        """
        return self.call("GET", self._path("/api/plugins/{id}/connections/{conn}/scopes", {"id": id, "conn": conn}), query, None)

    def read_connection_s_scopes_again(self, id: str, conn: str) -> Any:
        """Read a connection's scopes again.

        API 6: runs the manifest's scope source. Instance administrators, or the administrators of the connection's workspace. Scopes no longer listed go, with their bindings.

        ``POST /api/plugins/{id}/connections/{conn}/scopes/refresh`` · requires any role.
        """
        return self.call("POST", self._path("/api/plugins/{id}/connections/{conn}/scopes/refresh", {"id": id, "conn": conn}), None, None)

    def bind_connection_s_scopes_to_workspaces(self, id: str, conn: str, body: Any) -> Any:
        """Bind a connection's scopes to workspaces.

        API 6: bindings maps scope IDs to workspace IDs ("" unbinds), for an instance connection and workspaces the plugin is enabled for. A call naming a bound scope may be made by that workspace's members, and what the plugin reports for it belongs to that workspace. Audited as plugin.scope.bind.

        ``PUT /api/plugins/{id}/connections/{conn}/scopes`` · requires administrator.
        Body schema: ``PluginScopeBindings`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/plugins/{id}/connections/{conn}/scopes", {"id": id, "conn": conn}), None, body)

    def list_plugin_s_gated_calls(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a plugin's gated calls.

        API 6: calls of handlers with approval, newest first: who asked, the input's digest, the approval and its state, and the result once run. Instance administrators see all; others their own and those of workspaces they administer (results only for their own).

        ``GET /api/plugins/{id}/approvals`` · requires any role.
        """
        return self.call("GET", self._path("/api/plugins/{id}/approvals", {"id": id}), query, None)

    def list_plugin_connections_data_source_may_use(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List plugin connections a data source may use.

        API 6 (connection.share): kind is the data source kind. Connections of plugins sharing that kind which the caller may use: instance administrators, or administrators of the connection's workspace.

        ``GET /api/plugins/shared-connections`` · requires any role.
        """
        return self.call("GET", "/api/plugins/shared-connections", query, None)

    def list_plugin_provisioners(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List plugin provisioners.

        API 6 (contributes.provisioners): what plugins can create for Core's editors, filtered by consumer (backup-repository, log-archive or workspace-storage), with the connections the caller may use.

        ``GET /api/plugins/provisioners`` · requires any role.
        """
        return self.call("GET", "/api/plugins/provisioners", query, None)

    def provision_storage_through_plugin(self, id: str, prov: str, body: Any) -> Any:
        """Provision storage through a plugin.

        API 6: runs the provisioner's handler as the caller, who must administer the connection; its result, with credentials, goes to Core's consumer only, which seals them into what it creates (a backup repository, with a password Core generates). The response names what was created. Audited on both sides.

        ``POST /api/plugins/{id}/provisioners/{prov}`` · requires any role.
        Body schema: ``PluginProvisionInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/plugins/{id}/provisioners/{prov}", {"id": id, "prov": prov}), None, body)

    def scan_another_system_through_plugin(self, id: str, imp: str, body: Any) -> Any:
        """Scan another system through a plugin.

        API 6 (contributes.imports): queues the provider's scan as an Execution; fields are passed once and not kept. The items it finds are sealed and planned.

        ``POST /api/plugins/{id}/imports/{imp}`` · requires administrator.
        Body schema: ``PluginImportScanInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/plugins/{id}/imports/{imp}", {"id": id, "imp": imp}), None, body)

    def read_plugin_import_plan(self, id: str, imp: str, import_id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a plugin import plan.

        API 6: each item with its kind and plan: apply, unsupported (its module is not built yet) or invalid, and what applying did.

        ``GET /api/plugins/{id}/imports/{imp}/{importId}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/plugins/{id}/imports/{imp}/{importId}", {"id": id, "imp": imp, "importId": import_id}), query, None)

    def apply_plugin_import(self, id: str, imp: str, import_id: str, body: Any) -> Any:
        """Apply a plugin import.

        API 6: creates the chosen items through Core's own API as the caller, in dependency order, replacing {{ref:<key>}} with created IDs. version must be the plan's.

        ``POST /api/plugins/{id}/imports/{imp}/{importId}/apply`` · requires administrator.
        Body schema: ``PluginImportApplyInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/plugins/{id}/imports/{imp}/{importId}/apply", {"id": id, "imp": imp, "importId": import_id}), None, body)

    def list_databases(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List databases.

        PostgreSQL, Valkey and Redis servers on the Databases page: Core's own (administrators only), those discovered in managed servers' containers (status found until a monitoring login is added, gone when the container is no longer there) and those added by address. People who are not administrators see the instances they have a read permission on (kind database). The login's password is never returned; hasLogin says whether one is saved.

        ``GET /api/databases`` · requires administrator.
        """
        return self.call("GET", "/api/databases", query, None)

    def add_database_by_address(self, body: Any) -> Any:
        """Add a database by address.

        engine is postgres, valkey or redis. host and port (5432 or 6379 by default) are dialled through the outbound guard; allowPrivate lets it reach private addresses. throughAgent with environmentId connects to that port on the server's loopback through its agent (started with -tunnel) instead. password is write-only and sealed. Administrators only, never through a permission. Audited as databases.add.

        ``POST /api/databases`` · requires administrator.
        Body schema: ``DatabaseInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/databases", None, body)

    def read_databases_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Databases settings.

        backgroundSeconds is how often instances nobody is watching are sampled (5 to 300, 15 by default). longQuerySeconds and idleTransactionSeconds (1 to 86400, 60 by default) mark Postgres sessions running a query, or idle in a transaction, at least that long. alertRules are the starter alert rules, each off until turned on, with their thresholds; they raise alerts of type database.

        ``GET /api/databases/settings`` · requires administrator.
        """
        return self.call("GET", "/api/databases/settings", query, None)

    def change_databases_settings(self, body: Any) -> Any:
        """Change Databases settings.

        Current revision required; a threshold of 0 keeps its value, and alertRules left out keep the rules. Administrators only. Audited as databases.settings.

        ``PUT /api/databases/settings`` · requires administrator.
        Body schema: ``DatabaseSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/databases/settings", None, body)

    def read_database(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a database.

        Needs read on the database (administrators for Core's own). Administrators also get setup: copy-ready commands that make a read-only monitoring login.

        ``GET /api/databases/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/databases/{id}", {"id": id}), query, None)

    def change_database(self, id: str, body: Any) -> Any:
        """Change a database.

        Current revision required. An empty password keeps the saved one and clearLogin removes the login. Core's own instances take only name and backgroundSeconds (null uses the default); a discovered one stays on its container's server. Administrators only, never through a permission. Audited as databases.update.

        ``PUT /api/databases/{id}`` · requires administrator.
        Body schema: ``DatabaseInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/databases/{id}", {"id": id}), None, body)

    def remove_database(self, id: str) -> Any:
        """Remove a database.

        Removes an instance added by address, or a discovered one whose container is gone, from WeManageIt with its login; nothing changes on the database. 409 for Core's own and for discovered instances still there. Audited as databases.remove.

        ``DELETE /api/databases/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/databases/{id}", {"id": id}), None, None)

    def read_database_s_latest_sample(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a database's latest sample.

        The newest sample, taken now (shared with everyone watching) when there is none from the last 5 seconds. stale is true when it failed or is older than three intervals: a failed sample carries error and no values. Rates are per second, computed by Core from counters; null marks the first sample or a counter reset. A Postgres sample also has postgres: sessions (pg_stat_activity, with blockedBy, waiting and threshold flags), standbys or receiver, io (pg_stat_io) and statements (pg_stat_statements, or why not and the setup steps), and traffic: the container's network bytes per second from Observe's container metrics, or problem. A Valkey or Redis sample also has valkey: commands (INFO commandstats with the change per second), clients (CLIENT LIST, up to 200), slowLog (the 32 newest entries), latency (LATENCY LATEST), pubsub and replicas. Query text, Valkey command arguments, channel names and client addresses are raw only for administrators and holders of databases.sensitive, and not with mask=1; everyone else gets query text with literals masked and cut to 200 characters (queryMasked), arguments as ? (argsMasked), no channel names (namesHidden) and no client addresses (clientHidden, addrHidden). Serving them raw is audited as databases.query_text, without the text. Needs read on the database.

        ``GET /api/databases/{id}/sample`` · requires administrator.
        """
        return self.call("GET", self._path("/api/databases/{id}/sample", {"id": id}), query, None)

    def list_proxmox_clusters(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Proxmox clusters.

        Clusters read with API tokens; token secrets are never returned. nodes and guests count the last discovery; error is why the last one failed.

        ``GET /api/proxmox`` · requires administrator.
        """
        return self.call("GET", "/api/proxmox", query, None)

    def add_proxmox_cluster(self, body: Any) -> Any:
        """Add a Proxmox cluster.

        url is the cluster's HTTPS address; tokenId is user@realm!name and tokenSecret its write-only secret (a read-only PVEAuditor role is enough); fingerprint pins a self-signed certificate (SHA-256).

        ``POST /api/proxmox`` · requires administrator.
        Body schema: ``ProxmoxInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/proxmox", None, body)

    def update_proxmox_cluster(self, id: str, body: Any) -> Any:
        """Update a Proxmox cluster.

        Current version required. An empty tokenSecret keeps the saved one.

        ``PUT /api/proxmox/{id}`` · requires administrator.
        Body schema: ``ProxmoxInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/proxmox/{id}", {"id": id}), None, body)

    def remove_proxmox_cluster(self, id: str) -> Any:
        """Remove a Proxmox cluster.

        Removes it from WeManageIt; nothing changes on the cluster.

        ``DELETE /api/proxmox/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/proxmox/{id}", {"id": id}), None, None)

    def discover_proxmox_cluster(self, id: str) -> Any:
        """Discover a Proxmox cluster.

        Polls the cluster now instead of waiting for the background poll: nodes, virtual machines, LXC containers and storage, every guest's configuration (storage volumes and each storage's guests), health and the token's capabilities, and keeps them. 502 with why when the cluster cannot be read.

        ``POST /api/proxmox/{id}/discover`` · requires administrator.
        """
        return self.call("POST", self._path("/api/proxmox/{id}/discover", {"id": id}), None, None)

    def read_proxmox_cluster_s_inventory(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Proxmox cluster's inventory.

        The last discovered inventory; 404 before the first discovery.

        ``GET /api/proxmox/{id}/inventory`` · requires administrator.
        """
        return self.call("GET", self._path("/api/proxmox/{id}/inventory", {"id": id}), query, None)

    def read_proxmox_cluster_s_health(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Proxmox cluster's health.

        The last background poll (every 30 seconds): quorum, version, each node's health, HA resources and what the token may do (capabilities, from /access/permissions), why polling fails and how many times in a row, the WeManageIt Servers the inventory matched guests with (servers, by guest ID), and the guests an operation is queued or running on (busy).

        ``GET /api/proxmox/{id}/status`` · requires administrator.
        """
        return self.call("GET", self._path("/api/proxmox/{id}/status", {"id": id}), query, None)

    def list_proxmox_guest_operations(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Proxmox guest operations.

        The 50 latest power changes, migrations and snapshot changes, newest first; vmid filters to one guest.

        ``GET /api/proxmox/{id}/operations`` · requires administrator.
        """
        return self.call("GET", self._path("/api/proxmox/{id}/operations", {"id": id}), query, None)

    def read_proxmox_guest(self, id: str, vmid: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Proxmox guest.

        The discovered guest and what Proxmox says now: status, lock, HA state, IP addresses (QEMU guest agent or container interfaces), snapshots and the one it runs from (current), its WeManageIt Server and its 10 latest operations. errors lists what could not be read.

        ``GET /api/proxmox/{id}/guests/{vmid}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/proxmox/{id}/guests/{vmid}", {"id": id, "vmid": vmid}), query, None)

    def change_proxmox_guest_s_power_state(self, id: str, vmid: str, body: Any) -> Any:
        """Change a Proxmox guest's power state.

        action start, shutdown, reboot, stop, reset (virtual machines), suspend or resume. stop and reset need confirm, the guest's name. Templates are refused; 409 while another execution works on the guest.

        ``POST /api/proxmox/{id}/guests/{vmid}/power`` · requires administrator.
        Body schema: ``ProxmoxPowerInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/proxmox/{id}/guests/{vmid}/power", {"id": id, "vmid": vmid}), None, body)

    def check_where_proxmox_guest_can_move(self, id: str, vmid: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Check where a Proxmox guest can move.

        Each other node, whether Proxmox allows the move and why not, the guest's local disks and resources, whether it runs and whether HA manages it.

        ``GET /api/proxmox/{id}/guests/{vmid}/migrate`` · requires administrator.
        """
        return self.call("GET", self._path("/api/proxmox/{id}/guests/{vmid}/migrate", {"id": id, "vmid": vmid}), query, None)

    def migrate_proxmox_guest(self, id: str, vmid: str, body: Any) -> Any:
        """Migrate a Proxmox guest.

        Moves the guest to target, an online node: a running virtual machine live, with its local disks; a running container by restarting it.

        ``POST /api/proxmox/{id}/guests/{vmid}/migrate`` · requires administrator.
        Body schema: ``ProxmoxMigrateInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/proxmox/{id}/guests/{vmid}/migrate", {"id": id, "vmid": vmid}), None, body)

    def take_proxmox_snapshot(self, id: str, vmid: str, body: Any) -> Any:
        """Take a Proxmox snapshot.

        name: 2–40 letters, digits, - or _, starting with a letter. ram keeps a running virtual machine's memory.

        ``POST /api/proxmox/{id}/guests/{vmid}/snapshots`` · requires administrator.
        Body schema: ``ProxmoxSnapshotInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/proxmox/{id}/guests/{vmid}/snapshots", {"id": id, "vmid": vmid}), None, body)

    def roll_proxmox_guest_back_to_snapshot(self, id: str, vmid: str, snapshot: str, body: Any) -> Any:
        """Roll a Proxmox guest back to a snapshot.

        confirm is the guest's name; start starts it afterwards. Everything written since the snapshot is lost.

        ``POST /api/proxmox/{id}/guests/{vmid}/snapshots/{snapshot}/rollback`` · requires administrator.
        Body schema: ``ProxmoxSnapshotChange`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/proxmox/{id}/guests/{vmid}/snapshots/{snapshot}/rollback", {"id": id, "vmid": vmid, "snapshot": snapshot}), None, body)

    def delete_proxmox_snapshot(self, id: str, vmid: str, snapshot: str, body: Any) -> Any:
        """Delete a Proxmox snapshot.

        confirm is the guest's name.

        ``DELETE /api/proxmox/{id}/guests/{vmid}/snapshots/{snapshot}`` · requires administrator.
        Body schema: ``ProxmoxSnapshotChange`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("DELETE", self._path("/api/proxmox/{id}/guests/{vmid}/snapshots/{snapshot}", {"id": id, "vmid": vmid, "snapshot": snapshot}), None, body)

    def list_proxmox_backups(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Proxmox backups.

        Backups on the cluster's backup storages, newest first, with Proxmox Backup Server's verification and WeManageIt's last successful verification, and WeManageIt's 50 latest backup, restore and verification records. errors lists storages that could not be read.

        ``GET /api/proxmox/{id}/backups`` · requires administrator.
        """
        return self.call("GET", self._path("/api/proxmox/{id}/backups", {"id": id}), query, None)

    def back_up_proxmox_guest(self, id: str, body: Any) -> Any:
        """Back up a Proxmox guest.

        vzdump of a discovered guest to a storage that holds backups. mode snapshot (default), suspend or stop. The record's consistency says whether the QEMU guest agent froze the file systems, the guest was stopped, or the copy is crash-consistent.

        ``POST /api/proxmox/{id}/backups`` · requires administrator.
        Body schema: ``ProxmoxBackupInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/proxmox/{id}/backups", {"id": id}), None, body)

    def verify_proxmox_backup(self, id: str, body: Any) -> Any:
        """Verify a Proxmox backup.

        Restores the backup to a temporary guest (next free ID, unique MACs, not started) on storage, checks its configuration and disks, then removes it with its disks.

        ``POST /api/proxmox/{id}/backups/verify`` · requires administrator.
        Body schema: ``ProxmoxVerifyInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/proxmox/{id}/backups/verify", {"id": id}), None, body)

    def restore_proxmox_backup(self, id: str, body: Any) -> Any:
        """Restore a Proxmox backup.

        As a new guest (targetVmid, or 0 for the next free ID) on storage, or with overwrite over the original guest, which must be stopped. start starts it afterwards.

        ``POST /api/proxmox/{id}/backups/restore`` · requires administrator.
        Body schema: ``ProxmoxRestoreInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/proxmox/{id}/backups/restore", {"id": id}), None, body)

    def list_guest_update_plans(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List guest update plans.

        The cluster's 50 latest plans with their runs and recovery reports.

        ``GET /api/proxmox/{id}/update-plans`` · requires administrator.
        """
        return self.call("GET", self._path("/api/proxmox/{id}/update-plans", {"id": id}), query, None)

    def plan_guest_update(self, id: str, body: Any) -> Any:
        """Plan a guest update.

        A discovered guest (not a template). method guest-agent (virtual machines; reads the system through the QEMU guest agent) or agent (environmentId of the WeManageIt agent in the guest; needed for LXC). reboot never, if-required (default) or always; healthUrl optional http(s); rollback defaults to true. commands lists the steps; the plan waits for approval.

        ``POST /api/proxmox/{id}/update-plans`` · requires administrator.
        Body schema: ``ProxmoxUpdatePlanInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/proxmox/{id}/update-plans", {"id": id}), None, body)

    def approve_or_reject_guest_update_plan(self, id: str, body: Any) -> Any:
        """Approve or reject a guest update plan.

        403 when a second approver is required and you made the plan; 409 once decided.

        ``POST /api/proxmox-update-plans/{id}/decision`` · requires administrator.
        Body schema: ``ProxmoxUpdateDecision`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/proxmox-update-plans/{id}/decision", {"id": id}), None, body)

    def update_guest(self, id: str, body: Any) -> Any:
        """Update a guest.

        Needs the plan's digest and approval; 409 outside required maintenance windows without override (a reason) or while the guest is updating. Takes a Proxmox snapshot, upgrades, restarts when the plan says, checks health within the health window and, on failure with rollback on, rolls back to the snapshot; the run's report records each step.

        ``POST /api/proxmox-update-plans/{id}/run`` · requires administrator.
        Body schema: ``ProxmoxUpdateRunInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/proxmox-update-plans/{id}/run", {"id": id}), None, body)

    def read_guest_update_rules(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read guest update rules.

        ``GET /api/proxmox-updates/settings`` · requires administrator.
        """
        return self.call("GET", "/api/proxmox-updates/settings", query, None)

    def save_guest_update_rules(self, body: Any) -> Any:
        """Save guest update rules.

        Current version required. secondApprover; windows as in remediation policies; requireWindow needs one; healthSeconds 10–3600; rebootMinutes 2–60.

        ``PUT /api/proxmox-updates/settings`` · requires administrator.
        Body schema: ``ProxmoxUpdateSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/proxmox-updates/settings", None, body)

    def check_pending_package_updates(self, id: str) -> Any:
        """Check pending package updates.

        Lists the server's pending package updates with its package manager (apt, dnf, apk or zypper, recognized from /etc/os-release) from its cached package lists, read-only, with when they were refreshed (metadataAt), security updates, restart needs and the command's output as evidence; keeps the result. Needs host management on and the agent's -host-root.

        ``POST /api/environments/{id}/host/updates/check`` · requires administrator.
        """
        return self.call("POST", self._path("/api/environments/{id}/host/updates/check", {"id": id}), None, None)

    def read_last_package_update_check(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the last package update check.

        404 before the first check.

        ``GET /api/environments/{id}/host/updates`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/host/updates", {"id": id}), query, None)

    def read_server_s_fail_2ban(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Server's Fail2ban.

        Jails, banned addresses (at most 10,000; more is set beyond), bans per hour over 7 days and the latest Ban and Unban requests, as last read through the agent (every 5 minutes while host management is on). state is unknown before the first read, then ok, not_installed, not_running, unavailable or error.

        ``GET /api/environments/{id}/fail2ban`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/fail2ban", {"id": id}), query, None)

    def list_server_s_fail_2ban_history(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a Server's Fail2ban history.

        Newest first: bans and expiries Fail2ban made, and bans and unbans made from WeManageIt (source wemanageit, with who). limit (default 200, at most 1,000), before (an event id) pages; q filters to one address or jail. Kept 30 days by default.

        ``GET /api/environments/{id}/fail2ban/events`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/fail2ban/events", {"id": id}), query, None)

    def read_server_s_fail_2ban_now(self, id: str) -> Any:
        """Read a Server's Fail2ban now.

        Runs read-only fail2ban-client commands through the agent and keeps the result. Needs host management on and the agent's -host-root, or Fail2ban in a container.

        ``POST /api/environments/{id}/fail2ban/refresh`` · requires any role.
        """
        return self.call("POST", self._path("/api/environments/{id}/fail2ban/refresh", {"id": id}), None, None)

    def ban_address_with_fail_2ban(self, id: str, body: Any) -> Any:
        """Ban an address with Fail2ban.

        Bans one IPv4 or IPv6 address in jail, as a request that runs in the background and records each step (see Fail2ban requests). Addresses on the Never Ban list, WeManageIt's own and the caller's are refused. Waits for an approval when the Fail2ban approval policy asks (state approval). Audited.

        ``POST /api/environments/{id}/fail2ban/ban`` · requires operator or administrator.
        Body schema: ``Fail2banActionInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/fail2ban/ban", {"id": id}), None, body)

    def unban_address_with_fail_2ban(self, id: str, body: Any) -> Any:
        """Unban an address with Fail2ban.

        Lifts the address's ban in jail, or in every jail of the Server without one, as a request that runs in the background. Waits for an approval when the policy asks. Audited.

        ``POST /api/environments/{id}/fail2ban/unban`` · requires operator or administrator.
        Body schema: ``Fail2banActionInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/fail2ban/unban", {"id": id}), None, body)

    def read_fleet_s_firewalls(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the fleet's firewalls.

        Servers whose firewall is read (agent Servers with host management on, only those the caller may read): state, controlling engine, engines, rule counts, conflicts and when each was read, with blocked and allowed events per hour over 24 hours, top blocked sources and ports, recent events and the merged blocked-address count. live=1 reads again, in the background, every shown Server whose data is older than max seconds (1-5, default 5) unless live reads are off in the settings. Read-only: nothing changes on any Server.

        ``GET /api/firewall`` · requires any role.
        """
        return self.call("GET", "/api/firewall", query, None)

    def list_blocked_addresses_across_sources(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List blocked addresses across sources.

        Addresses and ranges blocked by the host firewall's own drop and reject rules and sets, Fail2ban bans and any other registered source (such as CrowdSec decisions), merged per address with every Server and source blocking it, most widely blocked first, at most 2,000. q narrows to an address or range; source to one source. Each source's state says whether it answered.

        ``GET /api/firewall/blocks`` · requires any role.
        """
        return self.call("GET", "/api/firewall/blocks", query, None)

    def read_pangolin_and_proxy_view(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Pangolin and proxy view.

        Each Server's proxy access log state and collection choices, request counts by outcome over hours (1, 24 or 168), a per-minute or per-hour series, routers with their rates, the most frequent paths, user agents and refused clients, 5xx and refused sign-in spikes, and the latest refused requests. server narrows to one Server. live=1 reads stale proxies again (max seconds, 1-5). Read-only.

        ``GET /api/firewall/proxy`` · requires any role.
        """
        return self.call("GET", "/api/firewall/proxy", query, None)

    def read_traffic_view(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the traffic view.

        Each Server's traffic sampler state, and over hours (1, 24 or 168) ending at end (RFC 3339, within 31 days; now when empty): totals, a per-minute or per-hour series, top talkers with DNS names, GeoIP and ports, top ports, processes, container egress, countries, networks and new destinations. server narrows to one Server, direction to out, in, local or forward. live=1 samples stale Servers again (max seconds, 1-5) while the window ends now. Only Servers the person may read. Read-only.

        ``GET /api/firewall/traffic`` · requires any role.
        """
        return self.call("GET", "/api/firewall/traffic", query, None)

    def list_traffic_flow_records(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List traffic flow records.

        Flow records over the same window, largest first: q is an address or CIDR range, port, process and container narrow further, limit is 1-1000 (100). 403 when server names a Server the person may not read. Read-only.

        ``GET /api/firewall/traffic/flows`` · requires any role.
        """
        return self.call("GET", "/api/firewall/traffic/flows", query, None)

    def read_what_is_collected_on_server(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read what is collected on a Server.

        Whether its proxy access log is read (on by default) and from which file, whether traffic is sampled (off by default), how often, and whether names are noted from DNS answers (trafficDns).

        ``GET /api/environments/{id}/firewall/collect`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/firewall/collect", {"id": id}), query, None)

    def choose_what_is_collected_on_server(self, id: str, body: Any) -> Any:
        """Choose what is collected on a Server.

        Needs write access to the Server and the Firewall Data Collection right (firewall.collect) or administrator. proxyPath is empty or a file below /var/log, /opt or /srv ending in .log or .json; trafficSeconds is 5-60. Current version required (409 when it changed). Audited. Changes nothing in any firewall.

        ``PUT /api/environments/{id}/firewall/collect`` · requires any role.
        Body schema: ``FirewallCollect`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/firewall/collect", {"id": id}), None, body)

    def read_cloudflare_view(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Cloudflare view.

        Connections with their zones (status, plan, security level), Cloudflare security events by action and per hour over 24 hours, top rules, countries, hosts, paths and sources, and the latest events. Read-only.

        ``GET /api/firewall/cloudflare`` · requires administrator.
        """
        return self.call("GET", "/api/firewall/cloudflare", query, None)

    def list_cloudflare_connections(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Cloudflare connections.

        Connections and their zones. Tokens are never returned.

        ``GET /api/firewall/cloudflare/connections`` · requires administrator.
        """
        return self.call("GET", "/api/firewall/cloudflare/connections", query, None)

    def add_cloudflare_connection(self, body: Any) -> Any:
        """Add a Cloudflare connection.

        name and token (Zone Read and Analytics Read). The token is sealed and never shown again or audited. Reads it at once in the background.

        ``POST /api/firewall/cloudflare/connections`` · requires administrator.
        Body schema: ``CloudflareInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/firewall/cloudflare/connections", None, body)

    def change_cloudflare_connection(self, id: str, body: Any) -> Any:
        """Change a Cloudflare connection.

        Rename it, or give a new token (empty keeps the saved one). Current revision required (409). Audited without the token.

        ``PUT /api/firewall/cloudflare/connections/{id}`` · requires administrator.
        Body schema: ``CloudflareInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/firewall/cloudflare/connections/{id}", {"id": id}), None, body)

    def remove_cloudflare_connection(self, id: str) -> Any:
        """Remove a Cloudflare connection.

        Forgets the connection, its token and zones; events already read stay until retention removes them. Audited.

        ``DELETE /api/firewall/cloudflare/connections/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/firewall/cloudflare/connections/{id}", {"id": id}), None, None)

    def read_cloudflare_connection_now(self, id: str) -> Any:
        """Read a Cloudflare connection now.

        Reads its zones, their security level and new security events. Changes nothing in Cloudflare.

        ``POST /api/firewall/cloudflare/connections/{id}/refresh`` · requires administrator.
        """
        return self.call("POST", self._path("/api/firewall/cloudflare/connections/{id}/refresh", {"id": id}), None, None)

    def list_cloudflare_changes(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Cloudflare changes.

        Whether Cloudflare Changes are on, the access rules and Under Attack periods WeManageIt made with their state and end date, and the last 100 changes asked for with each zone's outcome.

        ``GET /api/firewall/cloudflare/changes`` · requires administrator.
        """
        return self.call("GET", "/api/firewall/cloudflare/changes", query, None)

    def allow_or_stop_changes_on_cloudflare_connection(self, id: str, body: Any) -> Any:
        """Allow or stop changes on a Cloudflare connection.

        Allow Changes: turning it on needs the connection's name typed back and a recent sign-in. Turning it off refuses changes waiting on the connection and stops pushing CrowdSec's bans; rules already made end with their end date. Audited.

        ``PUT /api/firewall/cloudflare/connections/{id}/writes`` · requires administrator.
        Body schema: ``FirewallWritesInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/firewall/cloudflare/connections/{id}/writes", {"id": id}), None, body)

    def preview_cloudflare_change(self, body: Any) -> Any:
        """Preview a Cloudflare change.

        What a change would do: block (an address or a range Cloudflare takes, on zones, block or managed_challenge, 1 to 720 hours), unblock (rules WeManageIt made), under_attack (zones, up to the setting's hours), restore, sync_on (push CrowdSec's bans) or sync_off; whether it needs approval, the digest and what to type back. Needs Cloudflare Changes on and Allow Changes on the connection for changes that block more (409). Protected addresses are refused (400). Changes nothing.

        ``POST /api/firewall/cloudflare/changes/preview`` · requires administrator.
        Body schema: ``FirewallCloudflareActionInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/firewall/cloudflare/changes/preview", None, body)

    def make_cloudflare_change(self, body: Any) -> Any:
        """Make a Cloudflare change.

        Starts a previewed change: digest must match a fresh preview (409) and confirm must be what the preview names. Needs a recent sign-in, the change calendar (kind firewall.cloudflare.change) and, for changes that block more unless the policy says never, an approval by another administrator (state approval). Every access rule carries WeManageIt's note and end date and is removed only while that note is unchanged; Under Attack mode is restored only while it is still on. Each zone's outcome is audited; the token never is.

        ``POST /api/firewall/cloudflare/changes`` · requires administrator.
        Body schema: ``FirewallCloudflareActionInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/firewall/cloudflare/changes", None, body)

    def read_exposure_map(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the exposure map.

        Each Server the caller may read: its public addresses Core verified as its own and how (connection or interface), its ports declared against observed (listening, published by Docker, open from outside; expected, proxy entry) with a status in words, Traefik routers, Pangolin routes and expected ports; Cloudflare A and AAAA records pointing at those addresses (records pointing at no Server only for administrators), open and high finding counts, and whether external scans are on. Changes nothing.

        ``GET /api/firewall/exposure`` · requires any role.
        """
        return self.call("GET", "/api/firewall/exposure", query, None)

    def list_exposure_findings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List exposure findings.

        Findings on Servers the caller may read, most severe first: unexpected_port, outside_proxy, cert_expiring or dns_origin, with status (open, acknowledged, suppressed, resolved), owner, until and note. status (active, open, acknowledged, suppressed, resolved), kind and server narrow them. Viewer rights are applied in the query. 403 for a Server the caller may not read.

        ``GET /api/firewall/exposure/findings`` · requires any role.
        """
        return self.call("GET", "/api/firewall/exposure/findings", query, None)

    def acknowledge_suppress_assign_or_reopen_finding(self, id: str, body: Any) -> Any:
        """Acknowledge, suppress, assign or reopen a finding.

        Needs the Exposure Review right (firewall.exposure) or administrator, and execute access to the Server. status is open, acknowledged or suppressed; suppressing needs until, at most 365 days ahead; acknowledging may set until; the finding opens again when until passes. ownerId is an active person or empty. Current version required (409). A resolved finding cannot be changed; it opens again if seen again. Audited.

        ``PUT /api/firewall/exposure/findings/{id}`` · requires any role.
        Body schema: ``ExposureFindingInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/firewall/exposure/findings/{id}", {"id": id}), None, body)

    def read_server_s_expected_ports(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Server's expected ports.

        The ports people declared this Server is expected to expose (tcp or udp, with a note).

        ``GET /api/environments/{id}/firewall/expected`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/firewall/expected", {"id": id}), query, None)

    def declare_server_s_expected_ports(self, id: str, body: Any) -> Any:
        """Declare a Server's expected ports.

        Needs the Exposure Review right (firewall.exposure) or administrator, and write access to the Server. At most 500 ports; notes up to 200 characters. Current version required (409). Findings are evaluated again at once. Audited. Changes nothing in any firewall.

        ``PUT /api/environments/{id}/firewall/expected`` · requires any role.
        Body schema: ``ExpectedPorts`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/firewall/expected", {"id": id}), None, body)

    def read_server_s_listening_ports_now(self, id: str) -> Any:
        """Read a Server's listening ports now.

        Reads the Server's listening sockets and interface addresses through its agent when the last read is older than 5 seconds. 409 while live reads are off or host management is off. Read-only.

        ``POST /api/environments/{id}/firewall/exposure/refresh`` · requires any role.
        """
        return self.call("POST", self._path("/api/environments/{id}/firewall/exposure/refresh", {"id": id}), None, None)

    def list_external_scans(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List external scans.

        The last 100 scans whose vantage point and every target the caller may read (applied in the query), newest first.

        ``GET /api/firewall/exposure/scans`` · requires any role.
        """
        return self.call("GET", "/api/firewall/exposure/scans", query, None)

    def read_external_scan(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an external scan.

        A scan with every address and port it tried: open, closed or filtered, the first line a service sent, and the certificate read on TLS ports. 404 when the caller may not read all its Servers.

        ``GET /api/firewall/exposure/scans/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/firewall/exposure/scans/{id}", {"id": id}), query, None)

    def preview_external_scan(self, body: Any) -> Any:
        """Preview an external scan.

        What a scan would do, without starting it: the verified public addresses of each Server with their proof, ports and TLS names, what is refused and why, the port count, whether it is broad and needs approval, notes about the vantage point, and a digest. profile is common, observed or custom (ports, at most 1,024). Needs scans on, the External Exposure Scans right (firewall.scan) or administrator, and execute access to every Server and the vantage point. A typed address or name is never a target.

        ``POST /api/firewall/exposure/scans/preview`` · requires any role.
        Body schema: ``ExposureScanInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/firewall/exposure/scans/preview", None, body)

    def start_external_scan(self, body: Any) -> Any:
        """Start an external scan.

        Starts a previewed scan: digest must match the preview (409 when anything changed) and confirm must list every target address and only those. Needs a recent sign-in, the change calendar's consent (kind firewall.exposure.scan) and, when the policy asks, an approval (state approval). One scan runs at a time (409). The vantage point's agent scans one Server at a time with ownership checked again before each, at most 20 connections a second and 8 at once. Every step is audited.

        ``POST /api/firewall/exposure/scans`` · requires any role.
        Body schema: ``ExposureScanInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/firewall/exposure/scans", None, body)

    def stop_external_scan(self, id: str) -> Any:
        """Stop an external scan.

        Stops a waiting or running scan (closing its approval); the agent stops within about 5 seconds. Needs the External Exposure Scans right, administrator, or to have started it. 409 when it already finished. Audited.

        ``POST /api/firewall/exposure/scans/{id}/stop`` · requires any role.
        """
        return self.call("POST", self._path("/api/firewall/exposure/scans/{id}/stop", {"id": id}), None, None)

    def list_firewall_rule_sets(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List firewall rule sets.

        Declared rule sets for WeManageIt's own nftables table, with each rule in words and the Servers each is bound to that the caller may read (filtered in Core before anything is returned), with their drift. archived=1 includes archived ones. Changes nothing.

        ``GET /api/firewall/rulesets`` · requires any role.
        """
        return self.call("GET", "/api/firewall/rulesets", query, None)

    def create_firewall_rule_set(self, body: Any) -> Any:
        """Create a firewall rule set.

        Needs the Firewall Rule Changes right (firewall.rules) or administrator, and execute access to every Server in servers (agent-managed, host management on). Every token is validated: rule IDs, directions, actions, protocols, ports, addresses and networks, interfaces and comments; at most 500 rules. A Server has one rule set; binding moves it. Changes nothing on any Server. Audited.

        ``POST /api/firewall/rulesets`` · requires any role.
        Body schema: ``FirewallRuleSetInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/firewall/rulesets", None, body)

    def change_firewall_rule_set(self, id: str, body: Any) -> Any:
        """Change a firewall rule set.

        As creating, with the current version (409 when it changed); execute access is needed to every Server bound before or after. Changes nothing on any Server until a change is applied. Audited with the rules before and after.

        ``PUT /api/firewall/rulesets/{id}`` · requires any role.
        Body schema: ``FirewallRuleSetInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/firewall/rulesets/{id}", {"id": id}), None, body)

    def archive_firewall_rule_set(self, id: str) -> Any:
        """Archive a firewall rule set.

        Retires a rule set no Server is bound to (409 otherwise); it is kept, not deleted. Audited.

        ``POST /api/firewall/rulesets/{id}/archive`` · requires any role.
        """
        return self.call("POST", self._path("/api/firewall/rulesets/{id}/archive", {"id": id}), None, None)

    def list_firewall_rule_templates(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List firewall rule templates.

        Starting points: Default Deny Inbound, SSH From Management Addresses, Game Server Ports, and Pangolin and NetBird Ports, built with the management networks from the settings (ports Docker publishes are forwarded to containers and not filtered by any of them); from and to set the game server port range. problem says why one cannot be built yet.

        ``GET /api/firewall/rule-templates`` · requires any role.
        """
        return self.call("GET", "/api/firewall/rule-templates", query, None)

    def read_server_s_managed_firewall_rules(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Server's managed firewall rules.

        The rule set bound to the Server, what WeManageIt's table on it holds (from the agent's last read), drift (in_sync, not_applied, drifted, missing, unmanaged, none, unknown, changing), whether the agent may change it and why not, the change under way and the last 20 changes. Viewer rights apply.

        ``GET /api/environments/{id}/firewall/managed`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/firewall/managed", {"id": id}), query, None)

    def preview_firewall_change(self, id: str, body: Any) -> Any:
        """Preview a firewall change.

        Reads the Server's firewall again and answers what applying its rule set (kind apply) or removing WeManageIt's table (kind remove) would do, without doing it: the exact diff of the table, the script, each management path checked against the resulting rules (SSH from the management networks and the caller's address, loopback, established connections, IPv6 neighbour discovery), warnings, whether it is broad and needs approval, the names to type back and a digest. Needs rule changes on, the Firewall Rule Changes right or administrator, execute access to the Server, an approved agent started with -firewall-manage, no other change under way, and at most 512 management paths (409).

        ``POST /api/environments/{id}/firewall/changes/preview`` · requires any role.
        Body schema: ``FirewallChangeInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/firewall/changes/preview", {"id": id}), None, body)

    def apply_firewall_change(self, id: str, body: Any) -> Any:
        """Apply a firewall change.

        Starts a previewed change: digest must match a fresh preview (409 when anything changed), confirmServer must be the Server's name and confirmRuleSet the rule set's name (remove for a removal). Refused when a management path would be blocked. Needs a recent sign-in, the change calendar's consent (kind firewall.rules.apply) and, when the policy asks, an approval by someone with execute access to the Server (state approval). One change at a time per Server. The agent checks it all again, saves the previous table, loads the new one atomically and restores the previous one by itself unless the change is confirmed within the window (confirmMode auto: Core confirms once the agent answers a task sent after the change and opens a new connection to Core, which proves the agent reaches Core and nothing about SSH or other paths into the Server; manual: Keep Rules). Request, approval, apply, confirm and rollback are audited with the diff.

        ``POST /api/environments/{id}/firewall/changes`` · requires any role.
        Body schema: ``FirewallChangeInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/firewall/changes", {"id": id}), None, body)

    def adopt_server_s_managed_firewall_rules(self, id: str) -> Any:
        """Adopt a Server's managed firewall rules.

        Makes what WeManageIt's table on the Server holds the declared rule set: the bound rule set when only this Server uses it, otherwise a new rule set bound to it. Changes nothing on the Server. Needs the Firewall Rule Changes right and execute access. Audited.

        ``POST /api/environments/{id}/firewall/adopt`` · requires any role.
        """
        return self.call("POST", self._path("/api/environments/{id}/firewall/adopt", {"id": id}), None, None)

    def list_firewall_changes(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List firewall changes.

        The last 100 changes on Servers the caller may read, newest first; server narrows them (403 for a Server the caller may not read).

        ``GET /api/firewall/changes`` · requires any role.
        """
        return self.call("GET", "/api/firewall/changes", query, None)

    def read_firewall_change(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a firewall change.

        A change with its diff, checks, state, window and who asked and answered. 404 when the caller may not read its Server.

        ``GET /api/firewall/changes/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/firewall/changes/{id}", {"id": id}), query, None)

    def keep_firewall_change(self, id: str) -> Any:
        """Keep a firewall change.

        Confirms a change in its window through the agent, which then keeps it. 502 when the agent cannot be reached or cannot open a new connection to Core: it then restores the previous rules when the window ends. 409 when rule changes were turned off: the change is rolled back instead. Audited.

        ``POST /api/firewall/changes/{id}/keep`` · requires any role.
        """
        return self.call("POST", self._path("/api/firewall/changes/{id}/keep", {"id": id}), None, None)

    def roll_back_firewall_change(self, id: str) -> Any:
        """Roll back a firewall change.

        Cancels a change waiting for approval or to run, or asks the agent to restore the previous rules of a change in its window. 409 when it already finished. Audited.

        ``POST /api/firewall/changes/{id}/rollback`` · requires any role.
        """
        return self.call("POST", self._path("/api/firewall/changes/{id}/rollback", {"id": id}), None, None)

    def read_threat_intel(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read threat intel.

        Feeds with their kind, action, confidence, state, entry count and last sync (URLs and the catalog only for administrators; a token is never returned, only whether one is kept), and recent matches seen on Servers the caller may read (filtered in Core; matches seen only in Cloudflare events for administrators). Changes nothing.

        ``GET /api/firewall/threat-intel`` · requires any role.
        """
        return self.call("GET", "/api/firewall/threat-intel", query, None)

    def look_up_address_in_threat_intel(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Look up an address in threat intel.

        Which enabled feeds list the address (query address) now, with the listed range, its note and the feed's action and confidence. 400 for anything but one address. Changes nothing.

        ``GET /api/firewall/threat-intel/lookup`` · requires any role.
        """
        return self.call("GET", "/api/firewall/threat-intel/lookup", query, None)

    def add_threat_intel_feed(self, body: Any) -> Any:
        """Add a threat intel feed.

        Spamhaus DROP, Tor exit list, AbuseIPDB blacklist (token sealed, sent only as AbuseIPDB's Key header), an HTTPS URL of your own, or your own list of up to 1,000 entries. Off until enabled. Private, special and wider than /8 (IPv4) or /16 (IPv6) entries are refused. Audited without the token.

        ``POST /api/firewall/threat-intel/feeds`` · requires administrator.
        Body schema: ``FirewallFeedInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/firewall/threat-intel/feeds", None, body)

    def change_threat_intel_feed(self, id: str, body: Any) -> Any:
        """Change a threat intel feed.

        As adding, with the current version (409 when it changed). An empty token keeps the one kept. Audited without the token.

        ``PUT /api/firewall/threat-intel/feeds/{id}`` · requires administrator.
        Body schema: ``FirewallFeedInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/firewall/threat-intel/feeds/{id}", {"id": id}), None, body)

    def remove_threat_intel_feed(self, id: str) -> Any:
        """Remove a threat intel feed.

        Forgets the feed, its entries and matches. An active response rule that named it then matches nothing through it. Audited.

        ``DELETE /api/firewall/threat-intel/feeds/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/firewall/threat-intel/feeds/{id}", {"id": id}), None, None)

    def list_threat_intel_feed_s_entries(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a threat intel feed's entries.

        The feed (its URL only for administrators) and its live entries, at most 1,000, with more when there are others (q narrows to a range or address).

        ``GET /api/firewall/threat-intel/feeds/{id}/entries`` · requires any role.
        """
        return self.call("GET", self._path("/api/firewall/threat-intel/feeds/{id}/entries", {"id": id}), query, None)

    def sync_threat_intel_feed_now(self, id: str) -> Any:
        """Sync a threat intel feed now.

        Downloads the feed at once and answers its state (HTTPS only, at most 16 MiB and 100,000 entries, private addresses refused). Audited.

        ``POST /api/firewall/threat-intel/feeds/{id}/sync`` · requires administrator.
        """
        return self.call("POST", self._path("/api/firewall/threat-intel/feeds/{id}/sync", {"id": id}), None, None)

    def read_active_response(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read active response.

        Whether active response is on, the rules and the last 200 responses (rule narrows to one rule, q to an address or range), shown when the caller may read every Server the rule bans on (rules on Cloudflare zones or Local API connections only for administrators). Changes nothing.

        ``GET /api/firewall/response`` · requires any role.
        """
        return self.call("GET", "/api/firewall/response", query, None)

    def create_active_response_rule(self, body: Any) -> Any:
        """Create an active response rule.

        Needs the Firewall Active Response right (firewall.response) or administrator and execute access to every Server named; Cloudflare zones and Local API connections need an administrator. A new rule is in Dry Run and bans nothing. Audited.

        ``POST /api/firewall/response/rules`` · requires any role.
        Body schema: ``FirewallResponseRuleInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/firewall/response/rules", None, body)

    def preview_unsaved_active_response_rule(self, body: Any) -> Any:
        """Preview an unsaved active response rule.

        The addresses the condition holds for now (protected ones marked), where each engine would ban, and warnings, such as what a host ban does not cover for ports Docker publishes. Changes nothing.

        ``POST /api/firewall/response/rules/preview`` · requires any role.
        Body schema: ``FirewallResponseRuleInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/firewall/response/rules/preview", None, body)

    def change_active_response_rule(self, id: str, body: Any) -> Any:
        """Change an active response rule.

        As creating, with the current version (409 when it changed). Refused while the rule enforces or waits for approval (409): return it to Dry Run first. Audited with the rule before and after.

        ``PUT /api/firewall/response/rules/{id}`` · requires any role.
        Body schema: ``FirewallResponseRuleInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/firewall/response/rules/{id}", {"id": id}), None, body)

    def preview_active_response_rule(self, id: str) -> Any:
        """Preview an active response rule.

        As previewing an unsaved rule, with the digest and the name to type back to enforce it.

        ``POST /api/firewall/response/rules/{id}/preview`` · requires any role.
        """
        return self.call("POST", self._path("/api/firewall/response/rules/{id}/preview", {"id": id}), None, None)

    def enforce_active_response_rule(self, id: str, body: Any) -> Any:
        """Enforce an active response rule.

        Needs Active Response on in the settings, the preview's digest (409 when the rule changed), the rule's name typed back, a recent sign-in, the change calendar (kind firewall.response.enforce) and, unless the policy says never, an approval by someone else with the right (state approval). The caller owns the rule's bans: each goes through CrowdSec's or Fail2ban's own guarded path, or a Cloudflare access rule, as them, with their rights checked again each time. Audited.

        ``POST /api/firewall/response/rules/{id}/enforce`` · requires any role.
        Body schema: ``FirewallEnforceInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/firewall/response/rules/{id}/enforce", {"id": id}), None, body)

    def return_active_response_rule_to_dry_run(self, id: str) -> Any:
        """Return an active response rule to Dry Run.

        Stops a rule enforcing or waiting for approval (the approval is closed); bans already made end with their duration. Audited.

        ``POST /api/firewall/response/rules/{id}/dry-run`` · requires any role.
        """
        return self.call("POST", self._path("/api/firewall/response/rules/{id}/dry-run", {"id": id}), None, None)

    def archive_active_response_rule(self, id: str) -> Any:
        """Archive an active response rule.

        Retires a rule in Dry Run (409 otherwise); it is kept, not deleted. Audited.

        ``POST /api/firewall/response/rules/{id}/archive`` · requires any role.
        """
        return self.call("POST", self._path("/api/firewall/response/rules/{id}/archive", {"id": id}), None, None)

    def undo_active_response_ban(self, id: str, body: Any) -> Any:
        """Undo an active response ban.

        Lifts a ban in force through each engine as the caller, after confirm repeats the address (400 otherwise). Needs the right and execute access to the rule's Servers. Audited.

        ``POST /api/firewall/response/{id}/undo`` · requires any role.
        Body schema: ``FirewallUndoInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/firewall/response/{id}/undo", {"id": id}), None, body)

    def list_security_events(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List security events.

        Newest first by event time from the security event store: firewall log lines, ruleset changes, proxy refusals, Cloudflare events and other sources' events. source, action, environment and q (an address or range) filter; limit (default 200, at most 1,000) and before (the id of the last event shown) page. Addresses older than the full-address period (30 days at most) come truncated to /24 or /48. weight is how many events a sampled one stands for.

        ``GET /api/firewall/events`` · requires any role.
        """
        return self.call("GET", "/api/firewall/events", query, None)

    def list_firewall_engines(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List firewall engines.

        Every engine with its support tier, whether this version reads it, what it can do (detect, read_state, read_logs, read_bans) and how fresh its data is.

        ``GET /api/firewall/engines`` · requires any role.
        """
        return self.call("GET", "/api/firewall/engines", query, None)

    def read_firewall_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the firewall settings.

        Live reads, the background interval, log reading, event and full-address retention, each source's write budget and switch, GeoIP and its mirror, and the stored GeoIP databases.

        ``GET /api/firewall/settings`` · requires administrator.
        """
        return self.call("GET", "/api/firewall/settings", query, None)

    def save_firewall_settings(self, body: Any) -> Any:
        """Save the firewall settings.

        Current version required (409 when it changed). fullIpDays is at most 30. exposureSeconds is 60-3600 and certDays 1-90. exposureScans is the external scan kill switch: off by default, and turning it off stops waiting and running scans; turning it on needs scanVantage. scanRate is 1-20, scanConcurrency 1-8, scanApproval broad, always or never. Audited.

        ``PUT /api/firewall/settings`` · requires administrator.
        Body schema: ``FirewallSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/firewall/settings", None, body)

    def download_geo_i_p_databases_now(self) -> Any:
        """Download the GeoIP databases now.

        Downloads DB-IP's free country and ASN databases (CC BY 4.0) from download.db-ip.com or the mirror over HTTPS and keeps them. Needs GeoIP on. Audited.

        ``POST /api/firewall/geoip/update`` · requires administrator.
        """
        return self.call("POST", "/api/firewall/geoip/update", None, None)

    def read_server_s_firewall(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Server's firewall.

        Engines with their versions, default policies and capabilities, normalised rules (at most 5,000; truncated says more exist), Docker's published ports, conflicts, the controlling engine and the latest events. state is unknown before the first read, then ok, unavailable or error. live=1 reads it again first when its data is older than max seconds (1-5), waiting up to 3 seconds.

        ``GET /api/environments/{id}/firewall`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/firewall", {"id": id}), query, None)

    def read_server_s_firewall_now(self, id: str) -> Any:
        """Read a Server's firewall now.

        Runs read-only commands (nft -j list ruleset, iptables-save, firewall-cmd --list-all-zones) and reads UFW's files through the agent, and keeps the result. Changes nothing on the Server. Needs host management on and an agent that shares the host's network namespace.

        ``POST /api/environments/{id}/firewall/refresh`` · requires any role.
        """
        return self.call("POST", self._path("/api/environments/{id}/firewall/refresh", {"id": id}), None, None)

    def read_fleet_s_fail_2ban(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the fleet's Fail2ban.

        Servers whose Fail2ban was read (only those the caller may read), with banned addresses, bans in 24 hours, the busiest jail's bans in 15 minutes and whether that is a spike, and bans per hour over 7 days.

        ``GET /api/fail2ban`` · requires any role.
        """
        return self.call("GET", "/api/fail2ban", query, None)

    def list_addresses_fail_2ban_bans_across_fleet(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List addresses Fail2ban bans across the fleet.

        Each address with the Servers and jails banning it, most widely banned first, at most 1,000. q narrows to an address or range.

        ``GET /api/fail2ban/addresses`` · requires any role.
        """
        return self.call("GET", "/api/fail2ban/addresses", query, None)

    def list_fail_2ban_ban_and_unban_requests(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Fail2ban Ban and Unban requests.

        Newest first, at most 100; environment narrows to one Server. Only requests whose every Server the caller may read.

        ``GET /api/fail2ban/requests`` · requires any role.
        """
        return self.call("GET", "/api/fail2ban/requests", query, None)

    def ban_address_on_several_servers(self, body: Any) -> Any:
        """Ban an address on several Servers.

        Ban Everywhere: bans the address in jail on each of servers that has it and the caller may run things on. Several Servers need a recent sign-in unless the settings turn that off. Same protection, approvals and audit as on one Server.

        ``POST /api/fail2ban/ban`` · requires operator or administrator.
        Body schema: ``Fail2banActionInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/fail2ban/ban", None, body)

    def unban_address_on_several_servers(self, body: Any) -> Any:
        """Unban an address on several Servers.

        Unban Everywhere: lifts the address's bans on servers, or on every Server banning it without servers, optionally in one jail.

        ``POST /api/fail2ban/unban`` · requires operator or administrator.
        Body schema: ``Fail2banActionInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/fail2ban/unban", None, body)

    def read_fail_2ban_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Fail2ban settings.

        History and count retention, ban spike thresholds, the Never Ban list and the approval policy.

        ``GET /api/fail2ban/settings`` · requires administrator.
        """
        return self.call("GET", "/api/fail2ban/settings", query, None)

    def save_fail_2ban_settings(self, body: Any) -> Any:
        """Save the Fail2ban settings.

        Current version required. Audited.

        ``PUT /api/fail2ban/settings`` · requires administrator.
        Body schema: ``Fail2banSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/fail2ban/settings", None, body)

    def read_server_s_crowd_sec(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Server's CrowdSec.

        Active decisions (at most 5,000; more is set beyond), alerts of the last 24 hours, bouncers and machines with whether they went stale, hub items, allowlists, decision counts and the latest requests, as last read through the agent with read-only cscli commands. state is unknown before the first read, then ok, not_installed, not_running, unavailable or error; lapi reports whether the Local API runs there.

        ``GET /api/environments/{id}/crowdsec`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/crowdsec", {"id": id}), query, None)

    def list_server_s_crowd_sec_history(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a Server's CrowdSec history.

        Newest first: decisions CrowdSec added (kind decision) and that ended, and bans and unbans made from WeManageIt (with who). Community blocklists are left out. limit (default 200, at most 1,000), before (an event id) pages; q filters to an address or text in the scenario. Addresses older than 30 days are kept as their network (truncated).

        ``GET /api/environments/{id}/crowdsec/events`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/crowdsec/events", {"id": id}), query, None)

    def read_server_s_crowd_sec_now(self, id: str) -> Any:
        """Read a Server's CrowdSec now.

        Runs read-only cscli commands through the agent and keeps the result. Needs the agent's -host-root, or CrowdSec in a container.

        ``POST /api/environments/{id}/crowdsec/refresh`` · requires any role.
        """
        return self.call("POST", self._path("/api/environments/{id}/crowdsec/refresh", {"id": id}), None, None)

    def ban_address_with_crowd_sec(self, id: str, body: Any) -> Any:
        """Ban an address with CrowdSec.

        Adds a decision (ban, captcha or throttle; 4h by default) on one address or range on this Server, as a request that runs in the background. Needs the Block and Unblock Addresses right (administrators hold it); confirm must repeat value. The Never Ban list, WeManageIt's own addresses and the caller's are refused, as are ranges holding them. Waits for an approval when the CrowdSec policy asks (state approval). Audited.

        ``POST /api/environments/{id}/crowdsec/ban`` · requires operator or administrator.
        Body schema: ``CrowdSecActionInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/crowdsec/ban", {"id": id}), None, body)

    def unban_address_with_crowd_sec(self, id: str, body: Any) -> Any:
        """Unban an address with CrowdSec.

        Deletes the decisions on value on this Server, or the one decision decisionId. Same right, confirmation, approvals and audit as Ban.

        ``POST /api/environments/{id}/crowdsec/unban`` · requires operator or administrator.
        Body schema: ``CrowdSecActionInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/crowdsec/unban", {"id": id}), None, body)

    def ask_for_crowd_sec_change(self, id: str, body: Any) -> Any:
        """Ask for a CrowdSec change.

        Reviewed changes on this Server: allowlist-add and allowlist-remove (an address or range on an allowlist), hub-upgrade (asks the Change Calendar first), bouncer-delete and machine-delete. confirm must name what the change names. Waits for an approval unless the settings turn reviews off. Audited.

        ``POST /api/environments/{id}/crowdsec/changes`` · requires administrator.
        Body schema: ``CrowdSecChangeInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/environments/{id}/crowdsec/changes", {"id": id}), None, body)

    def add_crowd_sec_bouncer(self, id: str, body: Any) -> Any:
        """Add a CrowdSec bouncer.

        Registers a bouncer with the Local API on this Server after a recent sign-in, and returns its API key this once: WeManageIt keeps no copy, and the key is never logged or audited.

        ``POST /api/environments/{id}/crowdsec/bouncers`` · requires administrator.
        Body schema: ``CrowdSecBouncerInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/crowdsec/bouncers", {"id": id}), None, body)

    def read_fleet_s_crowd_sec(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the fleet's CrowdSec.

        Servers whose CrowdSec was read (only those the caller may read) and CrowdSec connections, active decisions by scope, type and origin, alerts in 24 hours with their top scenarios, countries and networks, bouncers and machines, and new decisions per hour over 7 days. plugins lists installed plugins that look like CrowdSec ones.

        ``GET /api/crowdsec`` · requires any role.
        """
        return self.call("GET", "/api/crowdsec", query, None)

    def list_active_crowd_sec_decisions(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List active CrowdSec decisions.

        Newest first, at most limit (default 1,000, at most 5,000). q is an address (decisions on it or a range holding it), a range (decisions inside it) or text in the scenario; source (env:<id> or lapi:<id>), type, origin and scope match exactly.

        ``GET /api/crowdsec/decisions`` · requires any role.
        """
        return self.call("GET", "/api/crowdsec/decisions", query, None)

    def list_crowd_sec_alerts(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List CrowdSec alerts.

        Newest first, over hours (default 24). source narrows to a Server or connection; q to an address, scenario, country or network; before (Unix seconds) and limit page.

        ``GET /api/crowdsec/alerts`` · requires any role.
        """
        return self.call("GET", "/api/crowdsec/alerts", query, None)

    def list_crowd_sec_requests(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List CrowdSec requests.

        Ban, Unban and reviewed changes, newest first, at most 100; environment narrows to one Server. Only requests whose every Server the caller may read.

        ``GET /api/crowdsec/requests`` · requires any role.
        """
        return self.call("GET", "/api/crowdsec/requests", query, None)

    def ban_address_in_several_places(self, body: Any) -> Any:
        """Ban an address in several places.

        Bans value on each of servers running CrowdSec that the caller may run things on, and through each of connections with a machine credential. More than one place needs a recent sign-in unless the settings turn that off. Same right, confirmation, protection, approvals and audit as on one Server.

        ``POST /api/crowdsec/ban`` · requires operator or administrator.
        Body schema: ``CrowdSecActionInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/crowdsec/ban", None, body)

    def unban_address_in_several_places(self, body: Any) -> Any:
        """Unban an address in several places.

        Deletes the decisions on value on servers and connections, or everywhere a decision on it is held without either.

        ``POST /api/crowdsec/unban`` · requires operator or administrator.
        Body schema: ``CrowdSecActionInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/crowdsec/unban", None, body)

    def list_crowd_sec_connections(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List CrowdSec connections.

        Local APIs read for the fleet's decisions, with their state; never their credentials.

        ``GET /api/crowdsec/connections`` · requires any role.
        """
        return self.call("GET", "/api/crowdsec/connections", query, None)

    def add_crowd_sec_connection(self, body: Any) -> Any:
        """Add a CrowdSec connection.

        A Local API address with a bouncer API key (decisions, read-only) or a machine login (decisions, alerts, Ban and Unban), reached directly through the outbound guard or through relayServer's agent. The credential is sealed and never returned, logged or audited.

        ``POST /api/crowdsec/connections`` · requires administrator.
        Body schema: ``CrowdSecConnectionInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/crowdsec/connections", None, body)

    def change_crowd_sec_connection(self, id: str, body: Any) -> Any:
        """Change a CrowdSec connection.

        Current revision required. An empty secret keeps the one saved, unless the address or login changes. Audited.

        ``PUT /api/crowdsec/connections/{id}`` · requires administrator.
        Body schema: ``CrowdSecConnectionInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/crowdsec/connections/{id}", {"id": id}), None, body)

    def remove_crowd_sec_connection(self, id: str) -> Any:
        """Remove a CrowdSec connection.

        Removes the connection and what was read through it. Audited.

        ``DELETE /api/crowdsec/connections/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/crowdsec/connections/{id}", {"id": id}), None, None)

    def test_crowd_sec_connection(self, id: str) -> Any:
        """Test a CrowdSec connection.

        Reads the Local API once without keeping anything. Audited.

        ``POST /api/crowdsec/connections/{id}/test`` · requires administrator.
        """
        return self.call("POST", self._path("/api/crowdsec/connections/{id}/test", {"id": id}), None, None)

    def read_crowd_sec_connection_now(self, id: str) -> Any:
        """Read a CrowdSec connection now.

        Reads the Local API and keeps the result.

        ``POST /api/crowdsec/connections/{id}/refresh`` · requires any role.
        """
        return self.call("POST", self._path("/api/crowdsec/connections/{id}/refresh", {"id": id}), None, None)

    def read_crowd_sec_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the CrowdSec settings.

        How often CrowdSec is read, history retention, spike and staleness thresholds, hub alerts, the approval policy, reviews of changes and the recent sign-in for fleet requests.

        ``GET /api/crowdsec/settings`` · requires administrator.
        """
        return self.call("GET", "/api/crowdsec/settings", query, None)

    def save_crowd_sec_settings(self, body: Any) -> Any:
        """Save the CrowdSec settings.

        Current version required. Audited.

        ``PUT /api/crowdsec/settings`` · requires administrator.
        Body schema: ``CrowdSecSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/crowdsec/settings", None, body)

    def read_intrusion_protection(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Intrusion Protection.

        Addresses and ranges Fail2ban and CrowdSec block across the Servers the caller may read (community blocklists left out), blocked by both first, at most 1,000; the Never Ban list both share, with its version; and recent history of both.

        ``GET /api/intrusion`` · requires any role.
        """
        return self.call("GET", "/api/intrusion", query, None)

    def save_never_ban_list(self, body: Any) -> Any:
        """Save the Never Ban list.

        Addresses and ranges Fail2ban and CrowdSec never ban. Current version required. Audited.

        ``PUT /api/intrusion/never-ban`` · requires administrator.
        Body schema: ``NeverBanInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/intrusion/never-ban", None, body)

    def read_cloud_overview(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Cloud overview.

        Settings (the kill switch), provider connections with their rails and state, counts of cloud servers by kind (managed, agent, unmanaged, unknown) and their estimated monthly cost per currency. Needs View Cloud (cloud.read) or administrator; holders of View Cloud see only cloud servers linked to Servers they can read (restricted is set).

        ``GET /api/cloud`` · requires any role.
        """
        return self.call("GET", "/api/cloud", query, None)

    def list_cloud_providers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List cloud providers.

        Hetzner Cloud and DigitalOcean, with each fixed API endpoint, currency and the least-privilege token to create. Needs View Cloud.

        ``GET /api/cloud/provider-kinds`` · requires any role.
        """
        return self.call("GET", "/api/cloud/provider-kinds", query, None)

    def list_provider_connections(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List provider connections.

        Connections with what they allow (changes and destroy are off by default), their budget rails, state and counts. Tokens are never returned. Needs View Cloud.

        ``GET /api/cloud/providers`` · requires any role.
        """
        return self.call("GET", "/api/cloud/providers", query, None)

    def add_provider_connection(self, body: Any) -> Any:
        """Add a provider connection.

        The token is sealed with the secret storage and never returned, logged or audited; there is no address to set: each provider's endpoint is fixed. Turning changes or destroy on needs every rail above zero and a recent sign-in. Audited.

        ``POST /api/cloud/providers`` · requires administrator.
        Body schema: ``CloudConnectionInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/cloud/providers", None, body)

    def change_provider_connection(self, id: str, body: Any) -> Any:
        """Change a provider connection.

        Current revision required (409 when it changed). An empty token keeps the saved one. Loosening (changes or destroy on, a higher rail, a new token) needs a recent sign-in. Audited before and after, without the token.

        ``PUT /api/cloud/providers/{id}`` · requires administrator.
        Body schema: ``CloudConnectionInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/cloud/providers/{id}", {"id": id}), None, body)

    def archive_provider_connection(self, id: str) -> Any:
        """Archive a provider connection.

        Stops reading the account and turns changes off; records are kept. Refused (409) while servers WeManageIt created on it still exist. Audited.

        ``POST /api/cloud/providers/{id}/archive`` · requires administrator.
        """
        return self.call("POST", self._path("/api/cloud/providers/{id}/archive", {"id": id}), None, None)

    def read_provider_account_now(self, id: str) -> Any:
        """Read a provider account now.

        Reads the account's servers and catalog at once; changes nothing at the provider. Audited.

        ``POST /api/cloud/providers/{id}/refresh`` · requires administrator.
        """
        return self.call("POST", self._path("/api/cloud/providers/{id}/refresh", {"id": id}), None, None)

    def read_provider_s_catalog(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a provider's catalog.

        Server types with prices per location (allowed says whether the rails allow the size), locations and images, as last read. Needs View Cloud.

        ``GET /api/cloud/providers/{id}/catalog`` · requires any role.
        """
        return self.call("GET", self._path("/api/cloud/providers/{id}/catalog", {"id": id}), query, None)

    def list_cloud_servers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List cloud servers.

        Servers in the connected accounts (provider, kind, pool, gone=1 to include gone ones). Everything read from a provider is untrusted and bounded. Holders of View Cloud see only cloud servers linked to Servers they can read, filtered in the query.

        ``GET /api/cloud/servers`` · requires any role.
        """
        return self.call("GET", "/api/cloud/servers", query, None)

    def read_cloud_server(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a cloud server.

        404 when the caller may not read its Server.

        ``GET /api/cloud/servers/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/cloud/servers/{id}", {"id": id}), query, None)

    def read_cloud_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Cloud settings.

        The kill switch, approval policy and enrolment window. Needs View Cloud.

        ``GET /api/cloud/settings`` · requires any role.
        """
        return self.call("GET", "/api/cloud/settings", query, None)

    def create_cloud_server(self, body: Any) -> Any:
        """Create a cloud server.

        Needs Create Cloud Servers (cloud.provision) and a connection that allows changes; refused (409) with the kill switch on, by the change calendar or by the connection's rails (count, size, estimated monthly cost, unknown price). The name is a host name no Server or cloud server has. Needs a recent sign-in. Queued, or sent to Approvals when Cloud settings ask; the active Core sends it once with an idempotency tag and a single-use, short-lived enrolment key in the user data. Audited.

        ``POST /api/cloud/servers`` · requires any role.
        Body schema: ``CloudCreateInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/cloud/servers", None, body)

    def destroy_cloud_server(self, id: str, body: Any) -> Any:
        """Destroy a cloud server.

        Needs Destroy Cloud Servers (cloud.destroy, separated), the server's name typed, a recent sign-in and a connection that allows destroying. Only servers WeManageIt created whose provider tags prove it, never protected ones or ones with data volumes; at most five an hour per connection (429). Checked again at the provider before it is sent. Audited.

        ``POST /api/cloud/servers/{id}/destroy`` · requires any role.
        Body schema: ``CloudDestroyInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/cloud/servers/{id}/destroy", {"id": id}), None, body)

    def resize_stop_or_start_cloud_server(self, id: str, body: Any) -> Any:
        """Resize, stop or start a cloud server.

        kind stop (a clean shutdown), start, or resize (type, the new size; only while the server is off, keeping its disk). Needs Create Cloud Servers (cloud.provision) and a connection that allows changes; only servers WeManageIt created whose provider tags prove it, never a pool's (409). Stop and resize need the server's name typed (confirm) and a recent sign-in; a resize is checked against the connection's rails with the new price (409). Refused (409) with the kill switch on, by the change calendar, or while the server has another change waiting. Queued, or sent to Approvals when Cloud settings ask (approveChange); the active Core reads the server again and checks everything before it sends, and after a lost answer reads it before sending again (at most three tries). Audited (cloud.server.resize, .stop, .start).

        ``POST /api/cloud/servers/{id}/change`` · requires any role.
        Body schema: ``CloudChangeInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/cloud/servers/{id}/change", {"id": id}), None, body)

    def protect_cloud_server(self, id: str, body: Any) -> Any:
        """Protect a cloud server.

        Sets WeManageIt's own protection: a protected server is never destroyed through WeManageIt. Current version required; removing protection needs a recent sign-in. Needs Create Cloud Servers. Audited.

        ``POST /api/cloud/servers/{id}/protect`` · requires any role.
        Body schema: ``CloudProtectInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/cloud/servers/{id}/protect", {"id": id}), None, body)

    def list_cloud_activity(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Cloud activity.

        Creates, destroys, resizes, stops and starts, newest first (500 at most), with their state and the provider's answer. Holders of View Cloud see only changes to cloud servers linked to Servers they can read.

        ``GET /api/cloud/operations`` · requires any role.
        """
        return self.call("GET", "/api/cloud/operations", query, None)

    def list_cloud_housekeeping_findings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List cloud housekeeping findings.

        Billed servers that may not be needed, with their estimated monthly cost: unknown (tagged as WeManageIt's, no record proves it), not_enrolled (created by WeManageIt, its agent never enrolled or the outcome is unknown), unmanaged (found with no agent, so not in the Inventory), stopped (still billed) and idle (CPU averaged under 5% and never passed 20% over at least 12 hours of the newest readings). Read-only: nothing is stopped or destroyed because of a finding, and the provider is not called. Needs View Cloud; holders of View Cloud see only cloud servers linked to Servers they can read.

        ``GET /api/cloud/findings`` · requires any role.
        """
        return self.call("GET", "/api/cloud/findings", query, None)

    def cancel_cloud_change(self, id: str) -> Any:
        """Cancel a Cloud change.

        Only a change still waiting for approval or queued (409 otherwise); by the person who asked or an administrator. Audited.

        ``POST /api/cloud/operations/{id}/cancel`` · requires any role.
        """
        return self.call("POST", self._path("/api/cloud/operations/{id}/cancel", {"id": id}), None, None)

    def change_cloud_settings(self, body: Any) -> Any:
        """Change the Cloud settings.

        Current version required. Turning the kill switch on is immediate; turning it or an approval off needs a recent sign-in. approveChange left out keeps its value. Audited (cloud.killswitch.on and off).

        ``PUT /api/cloud/settings`` · requires administrator.
        Body schema: ``CloudSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/cloud/settings", None, body)

    def list_cloud_pools(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List cloud pools.

        Pools with their size, policy, mode, state (stopped by a safety brake with its reason), the autoscaler's last decision and signal, and the estimated monthly cost of one server and of the pool at its maximum. Needs View Cloud.

        ``GET /api/cloud/pools`` · requires any role.
        """
        return self.call("GET", "/api/cloud/pools", query, None)

    def add_cloud_pool(self, body: Any) -> Any:
        """Add a cloud pool.

        A pool of servers of one size, location and image on one connection, with its least and most servers and its autoscaling policy. Refused (409) when the pool at its maximum, with the connection's other pools at theirs and its servers outside pools, would pass a rail of the connection (servers, size, estimated monthly cost) or its price is unknown or older than a day. Mode starts Off; Propose and Act need a connection that allows changes, scale-in one that allows destroying and the Destroy Cloud Servers right (403); both, a higher maximum or minimum and a new size need a recent sign-in. Audited (cloud.pool.add).

        ``POST /api/cloud/pools`` · requires administrator.
        Body schema: ``CloudPoolInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/cloud/pools", None, body)

    def estimate_cloud_pool(self, body: Any) -> Any:
        """Estimate a cloud pool.

        What the pool would cost at its maximum and what the connection's rails leave, before it is saved; problem says why saving would be refused. pool=<id> when changing a pool. Changes nothing.

        ``POST /api/cloud/pools/estimate`` · requires administrator.
        Body schema: ``CloudPoolInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/cloud/pools/estimate", None, body)

    def read_cloud_pool(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a cloud pool.

        Needs View Cloud.

        ``GET /api/cloud/pools/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/cloud/pools/{id}", {"id": id}), query, None)

    def change_cloud_pool(self, id: str, body: Any) -> Any:
        """Change a cloud pool.

        Current version required (409). The connection cannot change. Checked against the rails as when adding. Turning scale-in on needs the Destroy Cloud Servers right; turning it off ends any drain at once. Audited (cloud.pool.change).

        ``PUT /api/cloud/pools/{id}`` · requires administrator.
        Body schema: ``CloudPoolInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/cloud/pools/{id}", {"id": id}), None, body)

    def archive_cloud_pool(self, id: str) -> Any:
        """Archive a cloud pool.

        Refused (409) while the pool still has servers. Audited.

        ``POST /api/cloud/pools/{id}/archive`` · requires administrator.
        """
        return self.call("POST", self._path("/api/cloud/pools/{id}/archive", {"id": id}), None, None)

    def list_pool_s_decisions(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a pool's decisions.

        The pool's last 200 decisions and changes, newest first: every scale-out, drain and scale-in, every time the autoscaler decided not to act and why, stops, resumes and changes to the pool. Needs View Cloud.

        ``GET /api/cloud/pools/{id}/events`` · requires any role.
        """
        return self.call("GET", self._path("/api/cloud/pools/{id}/events", {"id": id}), query, None)

    def resume_stopped_cloud_pool(self, id: str) -> Any:
        """Resume a stopped cloud pool.

        Lets the autoscaler of a pool it stopped (repeated errors, an unknown outcome, an unknown price, the anomaly brake or a lost server) run again; clears its errors and back-off. Needs a recent sign-in; refused (409) when the pool is not stopped. Audited.

        ``POST /api/cloud/pools/{id}/resume`` · requires administrator.
        """
        return self.call("POST", self._path("/api/cloud/pools/{id}/resume", {"id": id}), None, None)

    def read_cost_overview(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Cost overview.

        A month's (month=YYYY-MM, default this one) spend so far, forecast and last month in the reporting currency, with the rates used, currencies left out for want of a rate, top Servers and Stacks, the biggest changes and budget counts. Administrators and Manage Costs also get cost sources and what no Server carries. Needs View Costs; others see only the Servers they can read (restricted is set).

        ``GET /api/costs/summary`` · requires administrator.
        """
        return self.call("GET", "/api/costs/summary", query, None)

    def read_costs_by_dimension(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read costs by a dimension.

        Rows by server, stack, provider, source, service, tag, environment or unattached (by), with forecast, last month, change and six months of trend. A cost on a Server with several tags counts under each tag. Unattached needs Manage Costs.

        ``GET /api/costs/breakdown`` · requires administrator.
        """
        return self.call("GET", "/api/costs/breakdown", query, None)

    def read_cost_trend(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the cost trend.

        The last months' spend (months, default 13, at most 25), each split by by (default provider).

        ``GET /api/costs/trend`` · requires administrator.
        """
        return self.call("GET", "/api/costs/trend", query, None)

    def read_server_s_costs(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Server's costs.

        A Server's Cost tab: its provider lines and manual costs, its split over Stacks with the basis and days estimated for want of usage data, 13 months of trend and the budgets that cover it.

        ``GET /api/costs/servers/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/costs/servers/{id}", {"id": id}), query, None)

    def read_stack_s_costs(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Stack's costs.

        A saved Stack's part of its Server's cost, split over its containers, with trend and budgets.

        ``GET /api/costs/stacks/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/costs/stacks/{id}", {"id": id}), query, None)

    def list_what_costs_and_budgets_can_name(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List what costs and budgets can name.

        Servers, Stacks and (Manage Costs) tags, environments, providers, sources and Proxmox nodes, and the currencies with rates.

        ``GET /api/costs/options`` · requires administrator.
        """
        return self.call("GET", "/api/costs/options", query, None)

    def export_cost_lines(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Export cost lines.

        Every stored line of a month as plugins sent it, with its attribution; format=csv downloads it as CSV. Needs Manage Costs.

        ``GET /api/costs/lines`` · requires administrator.
        """
        return self.call("GET", "/api/costs/lines", query, None)

    def list_cost_budgets(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List cost budgets.

        Budgets with this month's spend, forecast, percentages, level and the last six months. People without Manage Costs see budgets on Servers and Stacks they can read.

        ``GET /api/costs/budgets`` · requires administrator.
        """
        return self.call("GET", "/api/costs/budgets", query, None)

    def add_cost_budget(self, body: Any) -> Any:
        """Add a cost budget.

        A monthly amount over all, a provider, source, Server, Stack (<server>/<name>), tag or environment, with Warn At and Alert At percentages and whether a forecast past Alert At warns. Raises Cost budget alerts. Audited.

        ``POST /api/costs/budgets`` · requires administrator.
        Body schema: ``CostBudget`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/costs/budgets", None, body)

    def change_cost_budget(self, id: str, body: Any) -> Any:
        """Change a cost budget.

        Current version required. Audited.

        ``PUT /api/costs/budgets/{id}`` · requires administrator.
        Body schema: ``CostBudget`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/costs/budgets/{id}", {"id": id}), None, body)

    def archive_cost_budget(self, id: str) -> Any:
        """Archive a cost budget.

        Stops its alerts and keeps its history. Audited.

        ``POST /api/costs/budgets/{id}/archive`` · requires administrator.
        """
        return self.call("POST", self._path("/api/costs/budgets/{id}/archive", {"id": id}), None, None)

    def list_manual_costs(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List manual costs.

        Licences, colocation, a fixed price per Server or Stack, costs split over a tag's Servers or a Proxmox node's Guests. Needs Manage Costs.

        ``GET /api/costs/manual`` · requires administrator.
        """
        return self.call("GET", "/api/costs/manual", query, None)

    def add_manual_cost(self, body: Any) -> Any:
        """Add a manual cost.

        Monthly, yearly (a twelfth a month) or once, from a month and optionally until one. Audited.

        ``POST /api/costs/manual`` · requires administrator.
        Body schema: ``CostManual`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/costs/manual", None, body)

    def change_manual_cost(self, id: str, body: Any) -> Any:
        """Change a manual cost.

        Current version required. Audited.

        ``PUT /api/costs/manual/{id}`` · requires administrator.
        Body schema: ``CostManual`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/costs/manual/{id}", {"id": id}), None, body)

    def end_manual_cost(self, id: str) -> Any:
        """End a manual cost.

        Ends it after a month (ends, default this month); it stays in the months it ran and is never deleted. Audited.

        ``POST /api/costs/manual/{id}/end`` · requires administrator.
        """
        return self.call("POST", self._path("/api/costs/manual/{id}/end", {"id": id}), None, None)

    def assign_unattached_cost_to_server(self, body: Any) -> Any:
        """Assign an unattached cost to a Server.

        Ties every cost of a resource the inventory could not match (ref as the unattached cost shows it) to a Server. Audited.

        ``POST /api/costs/assignments`` · requires administrator.
        Body schema: ``CostAssignInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/costs/assignments", None, body)

    def read_cost_source_now(self, id: str) -> Any:
        """Read a cost source now.

        Reads a plugin connection's cost lines for the current and previous month (and open months) now. Audited.

        ``POST /api/costs/sources/{id}/refresh`` · requires administrator.
        """
        return self.call("POST", self._path("/api/costs/sources/{id}/refresh", {"id": id}), None, None)

    def read_cost_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Cost settings.

        Reporting currency, allocation basis and per-Server overrides, idle capacity, the environment tag, ECB rates and overrides, tax and whether budget alerts carry amounts.

        ``GET /api/costs/settings`` · requires administrator.
        """
        return self.call("GET", "/api/costs/settings", query, None)

    def save_cost_settings(self, body: Any) -> Any:
        """Save the Cost settings.

        Needs a recent sign-in. Current version required (0 the first time). Audited.

        ``PUT /api/costs/settings`` · requires administrator.
        Body schema: ``CostSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/costs/settings", None, body)

    def list_package_update_plans(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List package update plans.

        The server's 10 latest reviewed plans, newest first, with their runs and evidence. stale marks plans a newer check replaced.

        ``GET /api/environments/{id}/host/update-plans`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/host/update-plans", {"id": id}), query, None)

    def review_package_update_plan(self, id: str, body: Any) -> Any:
        """Review a package update plan.

        From the latest check: packages it lists as pending (empty: all), reboot never, if-required (default) or always, and an optional Procedure that verifies the server afterwards. Returns the exact commands and the digest a run needs. 409 without a successful check.

        ``POST /api/environments/{id}/host/update-plans`` · requires administrator.
        Body schema: ``HostPackagePlanInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/host/update-plans", {"id": id}), None, body)

    def run_package_update_plan(self, id: str, body: Any) -> Any:
        """Run a package update plan.

        digest of the reviewed plan required. when now (202 Job; 409 outside required maintenance windows unless override gives a reason) or window (200 with the scheduled run, started when the next window opens). 409 when the plan is stale or another run of the server is scheduled or running. The run passes the backup gate, upgrades through the agent (-os-updates), restarts when the plan says and waits for a new boot time, checks again and runs the Procedure; it succeeds only when the packages are no longer pending and the Procedure succeeded.

        ``POST /api/host-update-plans/{id}/run`` · requires administrator.
        Body schema: ``HostPackageRunInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/host-update-plans/{id}/run", {"id": id}), None, body)

    def cancel_scheduled_package_update(self, id: str) -> Any:
        """Cancel a scheduled package update.

        409 unless scheduled.

        ``POST /api/host-update-runs/{id}/cancel`` · requires administrator.
        """
        return self.call("POST", self._path("/api/host-update-runs/{id}/cancel", {"id": id}), None, None)

    def read_package_update_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read package update settings.

        Maintenance windows, whether runs require them, minutes allowed for a restart, and whether a window is open (nextWindow is when the next starts).

        ``GET /api/host-updates/settings`` · requires administrator.
        """
        return self.call("GET", "/api/host-updates/settings", query, None)

    def save_package_update_settings(self, body: Any) -> Any:
        """Save package update settings.

        Current version required. windows as in remediation policies (at most 32); requireWindow needs one; rebootMinutes 2–120.

        ``PUT /api/host-updates/settings`` · requires administrator.
        Body schema: ``HostPackageSettingsInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/host-updates/settings", None, body)

    def read_host_uptime_and_restart_needs(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read host uptime and restart needs.

        Uptime, boot time, running kernel and whether a restart is needed (the distribution's flag with the packages that asked, or a kernel installed after the running one). Needs host management on and the agent's -host-root.

        ``GET /api/environments/{id}/host/status`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/host/status", {"id": id}), query, None)

    def list_physical_disks(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List physical disks.

        Requires enabled host management. Loop, RAM, device-mapper and software RAID devices are excluded.

        ``GET /api/environments/{id}/host/disks`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/host/disks", {"id": id}), query, None)

    def browse_host_directory(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Browse a host directory.

        Requires enabled host management. Read-only; at most 5000 entries.

        ``GET /api/environments/{id}/host/files`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/host/files", {"id": id}), query, None)

    def open_host_file(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Open a host file.

        For the editor. Requires enabled host management. Regular files up to 8 MiB; content is base64, sha256 its digest (send it as expect when saving an edit). Audited (host.download).

        ``GET /api/environments/{id}/host/files/content`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/host/files/content", {"id": id}), query, None)

    def download_host_file(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Download a host file.

        The file as an attachment (application/octet-stream). Requires enabled host management. Any size when the server's agent has the file channel (read-only; also for a server waiting for approval); up to 8 MiB through a host task on older agents. Audited (host.download).

        ``GET /api/environments/{id}/host/files/download`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/host/files/download", {"id": id}), query, None)

    def start_or_resume_host_upload(self, id: str, body: Any) -> Any:
        """Start or resume a host upload.

        path, size, create (refuse to replace a file: 409 at once), mode (octal, for a new file). The same user starting the same path, size and options within 24 hours resumes: received says how much the server already has. An older unfinished upload of the same path is replaced. Needs Host Management and Allow File Changes on, and an agent with the file channel (501 otherwise: upload with PUT content).

        ``POST /api/environments/{id}/host/files/uploads`` · requires administrator.
        Body schema: ``HostUploadInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/host/files/uploads", {"id": id}), None, body)

    def send_piece_of_host_upload(self, id: str, upload: str, body: Any) -> Any:
        """Send a piece of a host upload.

        The body is the next piece (at most 64 MiB); offset (query) must equal received, or the answer is 409 with received, to continue from. A piece that goes past the upload's size is refused (413) without writing past it. Pieces are written to a hidden part file beside the target.

        ``PATCH /api/environments/{id}/host/files/uploads/{upload}`` · requires administrator.
        Body schema: ``FileContent`` in the OpenAPI contract.
        """
        return self.call("PATCH", self._path("/api/environments/{id}/host/files/uploads/{upload}", {"id": id, "upload": upload}), None, body)

    def cancel_host_upload(self, id: str, upload: str) -> Any:
        """Cancel a host upload.

        Removes the upload's part file from the server at once (otherwise it is removed after 24 hours) and forgets the upload; one already gone is not an error. Needs the same switches as the upload.

        ``DELETE /api/environments/{id}/host/files/uploads/{upload}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/environments/{id}/host/files/uploads/{upload}", {"id": id, "upload": upload}), None, None)

    def finish_host_upload(self, id: str, upload: str, body: Any) -> Any:
        """Finish a host upload.

        Once received equals size: the part file is checked against the SHA-256 of what Core received (and sha256, when sent) and renamed into place with the same checks as PUT content (create, a replaced file keeps its mode and owner). Audited (files.upload).

        ``POST /api/environments/{id}/host/files/uploads/{upload}/commit`` · requires administrator.
        Body schema: ``HostUploadCommit`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/host/files/uploads/{upload}/commit", {"id": id, "upload": upload}), None, body)

    def read_server_s_file_settings(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a server's file settings.

        Whether Host Management (browsing) and Allow File Changes are on, and who changed the latter last.

        ``GET /api/environments/{id}/host/files/settings`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/host/files/settings", {"id": id}), query, None)

    def list_file_shares(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List file shares.

        Every share for holders of File sharing management (files.share) and administrators; otherwise only the shares the person holds a Manage grant on. state (active, archived or all; default active) and q (name or slug) filter. writable says whether grants above Read work now and writesUnavailable why not (the share is read-only, a volume share, or the server's Host Management or Allow File Changes is off).

        ``GET /api/file-shares`` · requires any role.
        """
        return self.call("GET", "/api/file-shares", query, None)

    def create_file_share(self, body: Any) -> Any:
        """Create a file share.

        Needs File sharing management. source is folder, mount, volume or remote (a gateway share: connectionId and a path that is a folder on that File Connection). A folder or mount share names environmentId and an absolute path that exists on the server as a directory; a volume share names a local-driver Docker volume, shared read-only. System folders (/, /etc, /root, /boot, /proc, /sys, /dev, /usr, /var/lib/docker and others) are refused unless allowSystem, which needs an administrator and a recent sign-in. slug (lowercase letters, digits and hyphens) is unique and is the share's name in the File Share page and protocols. Audited (fileshare.share.create).

        ``POST /api/file-shares`` · requires any role.
        Body schema: ``FileShareInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/file-shares", None, body)

    def list_sources_for_new_shares(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List sources for new shares.

        For environmentId (query): whether Host Management and Allow File Changes are on, the server's mounted disks (from the agent) and its Docker volumes. Needs File sharing management.

        ``GET /api/file-shares/sources`` · requires any role.
        """
        return self.call("GET", "/api/file-shares/sources", query, None)

    def read_file_share(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a file share.

        By ID or slug. For managers and holders of a Manage grant on it; 404 otherwise.

        ``GET /api/file-shares/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/file-shares/{id}", {"id": id}), query, None)

    def change_file_share(self, id: str, body: Any) -> Any:
        """Change a file share.

        Name, description, read-only, quota, largest file, protocols, hidden files and anonymous access; the source cannot change. version must match (409 otherwise). Anonymous upload needs an administrator and a recent sign-in. Audited (fileshare.share.update) with before and after.

        ``PUT /api/file-shares/{id}`` · requires any role.
        Body schema: ``FileShareInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/file-shares/{id}", {"id": id}), None, body)

    def archive_file_share(self, id: str) -> Any:
        """Archive a file share.

        Stops every kind of access at once and revokes its links; grants are kept for a restore and files are left untouched. Needs File sharing management. Audited (fileshare.share.archive).

        ``POST /api/file-shares/{id}/archive`` · requires any role.
        """
        return self.call("POST", self._path("/api/file-shares/{id}/archive", {"id": id}), None, None)

    def restore_file_share(self, id: str) -> Any:
        """Restore a file share.

        Brings an archived share back with its grants. Needs File sharing management. Audited (fileshare.share.restore).

        ``POST /api/file-shares/{id}/restore`` · requires any role.
        """
        return self.call("POST", self._path("/api/file-shares/{id}/restore", {"id": id}), None, None)

    def confirm_share_s_mount(self, id: str) -> Any:
        """Confirm a share's mount.

        For a disk or mount share whose disk changed (mountChanged): accepts the disk now mounted at its path, so access resumes. 409 when nothing is mounted there. Needs File sharing management. Audited.

        ``POST /api/file-shares/{id}/confirm-mount`` · requires any role.
        """
        return self.call("POST", self._path("/api/file-shares/{id}/confirm-mount", {"id": id}), None, None)

    def read_share_s_usage(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a share's usage.

        Bytes used as last measured (shares are measured at most hourly and after uploads) and the quota.

        ``GET /api/file-shares/{id}/usage`` · requires any role.
        """
        return self.call("GET", self._path("/api/file-shares/{id}/usage", {"id": id}), query, None)

    def measure_share_s_usage(self, id: str) -> Any:
        """Measure a share's usage.

        Measures the share's folder now through the server's agent (at most a million entries).

        ``POST /api/file-shares/{id}/usage`` · requires any role.
        """
        return self.call("POST", self._path("/api/file-shares/{id}/usage", {"id": id}), None, None)

    def list_share_s_grants(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a share's grants.

        Each grant's person, group or directory group, level (read, upload, write or manage), expiry, allowed addresses and protocols.

        ``GET /api/file-shares/{id}/grants`` · requires any role.
        """
        return self.call("GET", self._path("/api/file-shares/{id}/grants", {"id": id}), query, None)

    def grant_access_to_share(self, id: str, body: Any) -> Any:
        """Grant access to a share.

        principal is user (userId), group (groupId) or directory-group (providerId and directoryGroup, a group name the provider reports at sign-in). Levels above read need a writable share. Holders of a Manage grant can give at most write. allowCidrs are addresses or CIDR ranges (empty: anywhere); protocols limit how it is used (empty: all the share allows). One grant per principal and share (409). Audited (fileshare.grant.create).

        ``POST /api/file-shares/{id}/grants`` · requires any role.
        Body schema: ``FileShareGrantInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/file-shares/{id}/grants", {"id": id}), None, body)

    def change_grant(self, id: str, grant: str, body: Any) -> Any:
        """Change a grant.

        Level, expiry, addresses, protocols and note; the principal cannot change. Applies to open sessions at once. Audited (fileshare.grant.update).

        ``PUT /api/file-shares/{id}/grants/{grant}`` · requires any role.
        Body schema: ``FileShareGrantInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/file-shares/{id}/grants/{grant}", {"id": id, "grant": grant}), None, body)

    def revoke_grant(self, id: str, grant: str) -> Any:
        """Revoke a grant.

        Applies to open sessions at once. Audited (fileshare.grant.revoke).

        ``DELETE /api/file-shares/{id}/grants/{grant}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/file-shares/{id}/grants/{grant}", {"id": id, "grant": grant}), None, None)

    def search_people_and_groups_to_grant(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Search people and groups to grant.

        q (query) matches active people, Share Users, groups and directory groups seen at sign-in; at most 50.

        ``GET /api/file-shares/{id}/principals`` · requires any role.
        """
        return self.call("GET", self._path("/api/file-shares/{id}/principals", {"id": id}), query, None)

    def read_share_s_activity(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a share's activity.

        Transfers, changes and refusals, newest first: action (uploads, downloads, changes, signins, refused), protocol and user filter; limit (1-200, default 50) and before (the previous page's before) page through it. Kept 90 days. For managers, holders of a Manage grant on the share, and holders of Auditing.

        ``GET /api/file-shares/{id}/activity`` · requires any role.
        """
        return self.call("GET", self._path("/api/file-shares/{id}/activity", {"id": id}), query, None)

    def read_file_sharing_summary(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the File Sharing summary.

        Counts of shares by source, people with access, active links and the last 24 hours' transfers and refusals. Needs File sharing management.

        ``GET /api/file-sharing/summary`` · requires any role.
        """
        return self.call("GET", "/api/file-sharing/summary", query, None)

    def list_share_users(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Share Users.

        Accounts of kind share, which reach only the shares granted to them. q matches username, display name and email; state active, suspended, expired or pending; source local, ldap or sso. Needs File sharing management.

        ``GET /api/share-users`` · requires any role.
        """
        return self.call("GET", "/api/share-users", query, None)

    def create_share_user(self, body: Any) -> Any:
        """Create a Share User.

        source local (passwordMode invite, generate, set or none with sshKeys), ldap (providerId and directoryUsername; the directory password is checked at each sign-in) or sso (providerId and email: an invitation, the account appears at their first sign-in). expiresAt suspends them then; selfService; grants (shareId, level read, upload or write, allowCidrs). A generated password is in the answer only.

        ``POST /api/share-users`` · requires any role.
        Body schema: ``ShareUserInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/share-users", None, body)

    def list_share_user_sign_in_providers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Share User sign-in providers.

        Enabled identity providers, for New Share User. shareUsers says new sign-ins through it become Share Users.

        ``GET /api/share-users/providers`` · requires any role.
        """
        return self.call("GET", "/api/share-users/providers", query, None)

    def find_directory_account(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Find a directory account.

        provider and username: looks the account up with the provider's search bind. 404 when no single account matches.

        ``GET /api/share-users/directory`` · requires any role.
        """
        return self.call("GET", "/api/share-users/directory", query, None)

    def read_share_user(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Share User.

        ``GET /api/share-users/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/share-users/{id}", {"id": id}), query, None)

    def change_share_user(self, id: str, body: Any) -> Any:
        """Change a Share User.

        displayName, email, expiresAt, selfService and note. The username and source do not change.

        ``PUT /api/share-users/{id}`` · requires any role.
        Body schema: ``ShareUserInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/share-users/{id}", {"id": id}), None, body)

    def suspend_share_user(self, id: str) -> Any:
        """Suspend a Share User.

        Ends their sessions at once and their file sessions within a minute. Nothing is removed.

        ``POST /api/share-users/{id}/suspend`` · requires any role.
        """
        return self.call("POST", self._path("/api/share-users/{id}/suspend", {"id": id}), None, None)

    def resume_share_user(self, id: str) -> Any:
        """Resume a Share User.

        409 when they have expired: change the expiry first.

        ``POST /api/share-users/{id}/resume`` · requires any role.
        """
        return self.call("POST", self._path("/api/share-users/{id}/resume", {"id": id}), None, None)

    def send_share_user_set_up_link(self, id: str) -> Any:
        """Send a Share User a set-up link.

        Local Share Users with an email address: a single-use link, valid for 72 hours, to choose their password. Needs the mail server and public URL.

        ``POST /api/share-users/{id}/invite`` · requires any role.
        """
        return self.call("POST", self._path("/api/share-users/{id}/invite", {"id": id}), None, None)

    def set_share_user_s_password(self, id: str, body: Any) -> Any:
        """Set a Share User's password.

        Local Share Users. generate returns a new password, shown once; or password (12-72 bytes). Ends their sessions.

        ``POST /api/share-users/{id}/password`` · requires any role.
        Body schema: ``ShareUserPasswordInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/share-users/{id}/password", {"id": id}), None, body)

    def list_share_user_s_file_access_secrets(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a Share User's file access secrets.

        Their file access password and SSH keys: names, fingerprints, last use and expiry, never a value.

        ``GET /api/share-users/{id}/secrets`` · requires any role.
        """
        return self.call("GET", self._path("/api/share-users/{id}/secrets", {"id": id}), query, None)

    def add_file_access_secret(self, id: str, body: Any) -> Any:
        """Add a file access secret.

        kind password (generate, or password of 12-72 bytes; replaces the current one) or ssh-key (publicKey: ed25519, ECDSA, or RSA of 3072 bits or more); name; expiresAt. A generated password is in the answer only.

        ``POST /api/share-users/{id}/secrets`` · requires any role.
        Body schema: ``FileAccessSecretInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/share-users/{id}/secrets", {"id": id}), None, body)

    def revoke_file_access_secret(self, id: str, secret: str) -> Any:
        """Revoke a file access secret.

        Open file sessions using it end within a minute.

        ``POST /api/share-users/{id}/secrets/{secret}/revoke`` · requires any role.
        """
        return self.call("POST", self._path("/api/share-users/{id}/secrets/{secret}/revoke", {"id": id, "secret": secret}), None, None)

    def read_file_protocol_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read file protocol settings.

        SFTP and SCP, WebDAV and FTPS: each one's switch, listen address, options (scp, rsaKey, maxConnections, maxPerAddress, idleMinutes), host key fingerprint and known_hosts line (never the private key), and this Core's listener state (listening, sessions, last error, active or standby). available is false for protocols this version does not serve yet.

        ``GET /api/file-protocols`` · requires administrator.
        """
        return self.call("GET", "/api/file-protocols", query, None)

    def change_file_protocol(self, protocol: str, body: Any) -> Any:
        """Change a file protocol.

        enabled, listen (host:port, such as :2222), options, version (409 when it changed). Turning a protocol on needs a recent sign-in and makes its host key the first time. Applies within 5 seconds on every Core without a restart. SMB and NFS never listen on Core (400). Audited (fileshare.protocol.update).

        ``PUT /api/file-protocols/{protocol}`` · requires administrator.
        Body schema: ``FileProtocolInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/file-protocols/{protocol}", {"protocol": protocol}), None, body)

    def rotate_s_s_h_host_key(self) -> Any:
        """Rotate the SSH host key.

        Needs a recent sign-in. Makes a new Ed25519 key; the current key keeps answering for 7 days while OpenSSH clients with UpdateHostKeys learn the new one, then the new key answers. 409 while a rotation is under way. Audited (fileshare.hostkey.rotate).

        ``POST /api/file-protocols/sftp/rotate-key`` · requires administrator.
        """
        return self.call("POST", "/api/file-protocols/sftp/rotate-key", None, None)

    def read_file_share_page_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the File Share page settings.

        Path, hostname with its state (none, pending, verified or failed), the TXT record and token that prove it, the last check, the certificate's state once verified, and the page's title and help text.

        ``GET /api/file-page`` · requires administrator.
        """
        return self.call("GET", "/api/file-page", query, None)

    def change_file_share_page_settings(self, body: Any) -> Any:
        """Change the File Share page settings.

        title (at most 80 characters) and helpText (at most 500), one line each, shown on the File Share page. hostname (optional; "" removes it) sets the File Share hostname: a DNS name, not Core's own or a status page's; one on the same site as Core needs sameSite. A new hostname needs step-up, starts pending with a new token and is audited (fileshare.hostname.update). Audited (fileshare.page.update).

        ``PUT /api/file-page`` · requires administrator.
        Body schema: ``FilePageInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/file-page", None, body)

    def verify_file_share_hostname(self) -> Any:
        """Verify the File Share hostname.

        Checks the TXT record _wemanageit-files.<hostname> holds the token and that the hostname reaches this Core (/.well-known/wemanageit-files/<token>). Both pass: verified, and the hostname gets a certificate and serves only the File Share page. A failed re-check of a verified name keeps it verified and records the error. Audited (fileshare.hostname.verify).

        ``POST /api/file-page/domain/verify`` · requires administrator.
        """
        return self.call("POST", "/api/file-page/domain/verify", None, None)

    def list_l_a_n_connectors(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List LAN connectors.

        Per server: protocol, listen addresses, allowed client networks, presented shares (elsewhere: the share lives on another server and its traffic passes through this one), identity and state (off, starting, listening, option-missing, agent-too-old, port-in-use, offline, error).

        ``GET /api/file-connectors`` · requires administrator.
        """
        return self.call("GET", "/api/file-connectors", query, None)

    def add_l_a_n_connector(self, body: Any) -> Any:
        """Add a LAN connector.

        environmentId, protocol nfs (smb is refused: no sound pure-Go SMB server), listen (1–8 private addresses, ip or ip:port, port 2049 by default), allowCidrs (required, 1–64 networks within 10/8, 172.16/12, 192.168/16 or fc00::/7), shares (that allow NFS), identityId (the person or Share User whose grants it uses) and enabled. Read-only whatever the grants; options uid and gid (default 65534) are the owner clients see. Turning it on needs step-up. The server's agent must run with -file-connector nfs. 409 when the server already has one. Audited (fileshare.connector.create).

        ``POST /api/file-connectors`` · requires administrator.
        Body schema: ``FileConnectorInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/file-connectors", None, body)

    def read_server_s_connector_options(self, environment: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a server's connector options.

        Asks the server's agent which connector protocols its -file-connector option allows and lists its addresses, marking the private ones. problem says why it could not answer (offline, too old).

        ``GET /api/file-connectors/servers/{environment}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/file-connectors/servers/{environment}", {"environment": environment}), query, None)

    def read_l_a_n_connector(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a LAN connector.

        As in the list.

        ``GET /api/file-connectors/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/file-connectors/{id}", {"id": id}), query, None)

    def change_l_a_n_connector(self, id: str, body: Any) -> Any:
        """Change a LAN connector.

        As when adding, with the current version (409 when stale); the server and protocol stay. Core reconnects the agent with the new settings at once. Turning it on needs step-up. Audited (fileshare.connector.update).

        ``PUT /api/file-connectors/{id}`` · requires administrator.
        Body schema: ``FileConnectorInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/file-connectors/{id}", {"id": id}), None, body)

    def list_file_connections(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List File Connections.

        Needs File sharing management. Saved client connections (SFTP, FTPS, WebDAV) with their Credential's name, the shares that use them and the last check; for administrators also SSH Servers, as source ssh-server (read-through).

        ``GET /api/file-connections`` · requires any role.
        """
        return self.call("GET", "/api/file-connections", query, None)

    def add_file_connection(self, body: Any) -> Any:
        """Add a File Connection.

        Needs File sharing management and use of the Credential (an ssh Credential for sftp, a basic_auth one for ftps and webdav, whose allowed hosts must name the host). Hosts on private networks need an instance administrator; cloud metadata addresses are refused. options: tls (explicit or implicit, FTPS) and pinCertificate (the certificate is read and pinned now). viaEnvironmentId is not available yet (400). Audited (fileshare.connection.create).

        ``POST /api/file-connections`` · requires any role.
        Body schema: ``FileConnectionInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/file-connections", None, body)

    def read_file_connection(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a File Connection.

        Needs File sharing management.

        ``GET /api/file-connections/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/file-connections/{id}", {"id": id}), query, None)

    def change_file_connection(self, id: str, body: Any) -> Any:
        """Change a File Connection.

        As create, with the current version (409 when it changed). The protocol cannot change. Only an administrator may change where a connection an administrator saved goes. Audited (fileshare.connection.update).

        ``PUT /api/file-connections/{id}`` · requires any role.
        Body schema: ``FileConnectionInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/file-connections/{id}", {"id": id}), None, body)

    def test_file_connection(self, id: str) -> Any:
        """Test a File Connection.

        Connects as the caller and lists the base folder; the result is kept as the connection's last check.

        ``POST /api/file-connections/{id}/test`` · requires any role.
        """
        return self.call("POST", self._path("/api/file-connections/{id}/test", {"id": id}), None, None)

    def browse_file_connection(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Browse a File Connection.

        ?path= under the base folder, as the caller.

        ``GET /api/file-connections/{id}/files`` · requires any role.
        """
        return self.call("GET", self._path("/api/file-connections/{id}/files", {"id": id}), query, None)

    def download_from_file_connection(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Download from a File Connection.

        ?path=; sent as an attachment. Audited (fileshare.connection.download).

        ``GET /api/file-connections/{id}/files/download`` · requires any role.
        """
        return self.call("GET", self._path("/api/file-connections/{id}/files/download", {"id": id}), query, None)

    def list_transfer_jobs(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Transfer Jobs.

        Needs File sharing management. Each job with its last run and next run.

        ``GET /api/transfer-jobs`` · requires any role.
        """
        return self.call("GET", "/api/transfer-jobs", query, None)

    def add_transfer_job(self, body: Any) -> Any:
        """Add a Transfer Job.

        Needs File sharing management and the developer role in the workspace. Saves a Flow named Transfer: <name> with a File Transfer node, a Schedule (unless manual) and, with alerters, an On Failure alert; the saver (who the job runs as) needs Read on a source share (Read And Write to move), Upload Only or more on a target share, and use of a File Connection's Credential. Audited (fileshare.transferjob.create).

        ``POST /api/transfer-jobs`` · requires any role.
        Body schema: ``TransferJobInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/transfer-jobs", None, body)

    def read_transfer_job(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Transfer Job.

        Needs File sharing management. With its last 10 runs; editedInFlowBuilder when its Flow changed outside this form.

        ``GET /api/transfer-jobs/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/transfer-jobs/{id}", {"id": id}), query, None)

    def change_transfer_job(self, id: str, body: Any) -> Any:
        """Change a Transfer Job.

        As create, with the current version (409 when it changed, or when its Flow was edited in the Flow Builder). The saver becomes its owner. Audited (fileshare.transferjob.update).

        ``PUT /api/transfer-jobs/{id}`` · requires any role.
        Body schema: ``TransferJobInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/transfer-jobs/{id}", {"id": id}), None, body)

    def run_transfer_job(self, id: str, body: Any) -> Any:
        """Run a Transfer Job.

        dryRun answers 200 at once with what would be transferred (a TransferResult), changing nothing; otherwise the Flow is queued as the caller (202, runId). Audited (fileshare.transferjob.run).

        ``POST /api/transfer-jobs/{id}/run`` · requires any role.
        Body schema: ``TransferJobRun`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/transfer-jobs/{id}/run", {"id": id}), None, body)

    def read_file_sharing_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read File Sharing settings.

        Anonymous access limits: anonConnMbps (each connection, default 10), anonShareMbps (all anonymous connections to one share together, default 50) and anonSessions (anonymous connections on this Core, default 32); 0 means no limit. anonActive is the number of anonymous connections now.

        ``GET /api/file-sharing/settings`` · requires administrator.
        """
        return self.call("GET", "/api/file-sharing/settings", query, None)

    def change_file_sharing_settings(self, body: Any) -> Any:
        """Change File Sharing settings.

        anonConnMbps and anonShareMbps from 0 to 100000, anonSessions from 0 to 10000; 0 means no limit. Audited (fileshare.settings.update).

        ``PUT /api/file-sharing/settings`` · requires administrator.
        Body schema: ``FileSharingSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/file-sharing/settings", None, body)

    def list_share_s_public_links(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a share's public links.

        Needs File sharing management or a Manage grant. Active links first. A link's token is never shown again; hint is its last four characters. state is active, expired, revoked, limit (download limit reached) or locked (wrong passwords).

        ``GET /api/file-shares/{id}/links`` · requires any role.
        """
        return self.call("GET", self._path("/api/file-shares/{id}/links", {"id": id}), query, None)

    def make_public_link(self, id: str, body: Any) -> Any:
        """Make a public link.

        Needs File sharing management or a Manage grant. kind files (a folder or a file to download; allowUpload lets visitors upload into the folder) or dropbox (a folder visitors upload into and never see). expiresAt is required: at most 365 days, and no later than the creator's own access. password (8 to 72 bytes) is optional. The share must allow Web. The answer carries the url and token once. The link acts as its creator: it stops working when their access no longer allows it. Audited (fileshare.link.create).

        ``POST /api/file-shares/{id}/links`` · requires any role.
        Body schema: ``FileShareLinkInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/file-shares/{id}/links", {"id": id}), None, body)

    def revoke_public_link(self, id: str, link: str) -> Any:
        """Revoke a public link.

        Needs File sharing management or a Manage grant. The link stops working at once. Audited (fileshare.link.revoke).

        ``POST /api/file-shares/{id}/links/{link}/revoke`` · requires any role.
        """
        return self.call("POST", self._path("/api/file-shares/{id}/links/{link}/revoke", {"id": id, "link": link}), None, None)

    def allow_or_stop_file_changes(self, id: str, body: Any) -> Any:
        """Allow or stop file changes.

        Turning changes on asks you to confirm it's you; turning them off does not. Audited (files.settings).

        ``PUT /api/environments/{id}/host/files/settings`` · requires administrator.
        Body schema: ``HostFileSettingsInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/host/files/settings", {"id": id}), None, body)

    def upload_or_save_host_file(self, id: str, body: Any) -> Any:
        """Upload or save a host file.

        The body is the file: any size when the server's agent has the file channel (it streams to a hidden part file, checked by SHA-256, then renamed into place), at most 64 MiB on older agents. path is required; create=1 refuses to replace a file; expect is the sha256 an edit opened, and the save is refused (409) when the file changed since; mode (octal) applies to a new file, a replaced one keeps its mode and owner. Needs Host Management and Allow File Changes on, and an agent that changes files. Audited (files.upload, files.edit).

        ``PUT /api/environments/{id}/host/files/content`` · requires administrator.
        Body schema: ``FileContent`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/host/files/content", {"id": id}), None, body)

    def change_host_file_or_folder(self, id: str, body: Any) -> Any:
        """Change a host file or folder.

        action mkdir, rename (target, overwrite), delete (recursive for a folder with contents; links are removed, never followed) or chmod (mode). Never the root folder, /proc, /sys or /dev. Needs Host Management and Allow File Changes on. Audited (files.<action>).

        ``POST /api/environments/{id}/host/files/change`` · requires administrator.
        Body schema: ``FileChangeInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/environments/{id}/host/files/change", {"id": id}), None, body)

    def list_s_s_h_servers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List SSH Servers.

        Servers reached over SFTP with an SSH Credential. environment limits the list to those linked to one agent-managed server.

        ``GET /api/ssh-servers`` · requires administrator.
        """
        return self.call("GET", "/api/ssh-servers", query, None)

    def add_s_s_h_server(self, body: Any) -> Any:
        """Add an SSH Server.

        name, host (without a port), port (default 22), workspace and an SSH Credential from it, startPath (default /) and an optional linked environment. Nothing is checked on the server. Audited.

        ``POST /api/ssh-servers`` · requires administrator.
        Body schema: ``SSHServerInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/ssh-servers", None, body)

    def read_s_s_h_server(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an SSH Server.

        ``GET /api/ssh-servers/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/ssh-servers/{id}", {"id": id}), query, None)

    def update_s_s_h_server(self, id: str, body: Any) -> Any:
        """Update an SSH Server.

        As when adding one. Audited.

        ``PUT /api/ssh-servers/{id}`` · requires administrator.
        Body schema: ``SSHServerInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/ssh-servers/{id}", {"id": id}), None, body)

    def remove_s_s_h_server(self, id: str) -> Any:
        """Remove an SSH Server.

        Removes it from WeManageIt only; nothing on the server changes. Audited.

        ``DELETE /api/ssh-servers/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/ssh-servers/{id}", {"id": id}), None, None)

    def browse_s_s_h_server_folder(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Browse an SSH Server folder.

        Over SFTP as the SSH Credential's user; the caller needs use access to the Credential. At most 5000 entries. The Credential's pinned host keys and allowed hosts apply; cloud metadata addresses are refused.

        ``GET /api/ssh-servers/{id}/files`` · requires administrator.
        """
        return self.call("GET", self._path("/api/ssh-servers/{id}/files", {"id": id}), query, None)

    def open_s_s_h_server_file(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Open an SSH Server file.

        For the editor: regular files up to 8 MiB, base64, with sha256. Audited (files.download).

        ``GET /api/ssh-servers/{id}/files/content`` · requires administrator.
        """
        return self.call("GET", self._path("/api/ssh-servers/{id}/files/content", {"id": id}), query, None)

    def download_s_s_h_server_file(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Download an SSH Server file.

        The file as an attachment (application/octet-stream), up to 64 MiB. Audited (files.download).

        ``GET /api/ssh-servers/{id}/files/download`` · requires administrator.
        """
        return self.call("GET", self._path("/api/ssh-servers/{id}/files/download", {"id": id}), query, None)

    def upload_or_save_s_s_h_server_file(self, id: str, body: Any) -> Any:
        """Upload or save an SSH Server file.

        As for a host file: the body is the file (at most 64 MiB), with path, create, expect and mode. Written to a temporary file and renamed into place. Audited.

        ``PUT /api/ssh-servers/{id}/files/content`` · requires administrator.
        Body schema: ``FileContent`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/ssh-servers/{id}/files/content", {"id": id}), None, body)

    def change_s_s_h_server_file_or_folder(self, id: str, body: Any) -> Any:
        """Change an SSH Server file or folder.

        As for a host file: mkdir, rename, delete or chmod; never the root folder. Audited.

        ``POST /api/ssh-servers/{id}/files/change`` · requires administrator.
        Body schema: ``FileChangeInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/ssh-servers/{id}/files/change", {"id": id}), None, body)

    def read_server_monitoring_status(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read server monitoring status.

        Latest CPU, memory and disk sample, thresholds, active alerts and collection status per environment. Only agent-managed servers report metrics.

        ``GET /api/monitoring`` · requires any role.
        """
        return self.call("GET", "/api/monitoring", query, None)

    def read_infrastructure_overview(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Infrastructure Overview.

        Servers the caller may read with their latest usage (a live sample while someone has the overview open, refreshed every liveSeconds), thresholds and agent connection, what needs attention (open server, container, stack, Kubernetes and swarm alerts, threshold breaches, offline agents, waiting image updates and failed deployments, each with its open incident) and counts. unavailable names sources that could not be read. Calling it asks the active Core to sample usage live for 30 seconds. Items about a section the caller hid are left out, except critical ones, and the counts follow.

        ``GET /api/infrastructure/overview`` · requires any role.
        """
        return self.call("GET", "/api/infrastructure/overview", query, None)

    def read_historical_server_metrics(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read historical server metrics.

        Query range: 1h, 6h, 24h (default), 7d or 30d; environment limits it to one server. Percentages are averaged per bucket of about 300 per range.

        ``GET /api/monitoring/history`` · requires any role.
        """
        return self.call("GET", "/api/monitoring/history", query, None)

    def list_threshold_alerts(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List threshold alerts.

        Active alerts first, then the latest resolved alerts; at most 200.

        ``GET /api/monitoring/alerts`` · requires any role.
        """
        return self.call("GET", "/api/monitoring/alerts", query, None)

    def read_monitoring_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read monitoring settings.

        ``GET /api/monitoring/settings`` · requires any role.
        """
        return self.call("GET", "/api/monitoring/settings", query, None)

    def save_monitoring_settings(self, body: Any) -> Any:
        """Save monitoring settings.

        intervalSeconds 15–3600; retentionDays 1–365. Older samples and resolved alerts are pruned hourly.

        ``PUT /api/monitoring/settings`` · requires administrator.
        Body schema: ``MonitoringSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/monitoring/settings", None, body)

    def save_server_alert_thresholds(self, id: str, body: Any) -> Any:
        """Save server alert thresholds.

        Percentages 1–100; each warning must be below its critical level.

        ``PUT /api/monitoring/{id}/thresholds`` · requires administrator.
        Body schema: ``Thresholds`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/monitoring/{id}/thresholds", {"id": id}), None, body)

    def list_managed_servers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List managed servers.

        trustMode is what the agent reports it trusts for Core's certificate (pinned, both or public); trustProblem is its latest report that it cannot verify Core's certificate although the system's authorities trust it, until it reaches Core again; install is systemd for agents that upgrade their own binary; dockerRestricted is whether the agent runs with -docker-restricted, null for agents from before they reported it.

        ``GET /api/agents`` · requires any role.
        """
        return self.call("GET", "/api/agents", query, None)

    def read_agent_trust(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Agent Trust.

        Which authorities Core tells agents to trust for its certificate (mode: empty, pinned, both or public), what each server's agent reports, trust problems, and whether Core's public address is publicly trusted (checked at most hourly), with a warning when agents that pin Core's authority would refuse it.

        ``GET /api/agents/trust`` · requires administrator.
        """
        return self.call("GET", "/api/agents/trust", query, None)

    def set_agent_trust(self, body: Any) -> Any:
        """Set Agent Trust.

        Sets the mode Core sends agents in its trust answer: both before moving Core to a publicly trusted certificate, public after, pinned for Core's own authority only, or empty to send nothing. Agents take it at start and hourly, only when Core's current certificate verifies under it. Needs a recent sign-in (step-up). Audited (agents.trust).

        ``PUT /api/agents/trust`` · requires administrator.
        Body schema: ``AgentTrustInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/agents/trust", None, body)

    def list_servers_by_docker_restriction(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List servers by Docker restriction.

        Every approved Docker server with whether its agent runs with -docker-restricted, as it reports (restricted: true, false, or null for agents from before they reported it, which run unrestricted unless set up by hand), with counts. Before the restriction becomes the default for new installs, shows which servers run without it.

        ``GET /api/agents/docker-restriction`` · requires administrator.
        """
        return self.call("GET", "/api/agents/docker-restriction", query, None)

    def check_server_against_docker_restriction(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Check a server against the Docker restriction.

        What an agent with -docker-restricted would refuse on this server: its containers (as Docker inspects them, were they created again; the agent's own container is left out) and Swarm services, and its Stacks, were they deployed again (a Git Stack with the configuration Compose rendered at its last deploy, else unchecked). Asks the server's Docker engine through its agent, so the server must be online and awake; otherwise, or when its agent already runs restricted, unchecked says why and findings is left out. 404 for an unknown, revoked or Kubernetes server.

        ``GET /api/agents/{id}/docker-restriction`` · requires administrator.
        """
        return self.call("GET", self._path("/api/agents/{id}/docker-restriction", {"id": id}), query, None)

    def update_server_name_and_tags(self, id: str, body: Any) -> Any:
        """Update server name and tags.

        ``PUT /api/agents/{id}`` · requires administrator.
        Body schema: ``AgentInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/agents/{id}", {"id": id}), None, body)

    def revoke_server_identity(self, id: str) -> Any:
        """Revoke a server identity.

        Permanent; active requests are canceled.

        ``POST /api/agents/{id}/revoke`` · requires administrator.
        """
        return self.call("POST", self._path("/api/agents/{id}/revoke", {"id": id}), None, None)

    def approve_server_waiting_for_approval(self, id: str, body: Any) -> Any:
        """Approve a server waiting for approval.

        A server enrolled with a key that does not approve servers at once gets no tags and only read requests until approved; approval applies its key's tags. fingerprint is what the server printed at enrolment (at least its first 8 hex digits): required for recovery servers, checked whenever given, 400 when it does not match. 409 for a revoked server. Audited.

        ``POST /api/agents/{id}/approve`` · requires administrator.
        Body schema: ``AgentApprove`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/agents/{id}/approve", {"id": id}), None, body)

    def write_command_that_changes_server_s_agent_options(self, id: str, body: Any) -> Any:
        """Write the command that changes a server's agent options.

        Agent options are switched on from the server, never by Core, so a compromised account cannot give itself more access. options are the options the agent should run with, by flag name: host-root, backups, backup-commands, machine-backups, builds, projects, terminal, os-updates, host-scripts, compliance-tools, uptime, tunnel (SSH Logins), file-connector, plugin-relay, system-roots and docker-restricted; other flags the agent runs with are kept. method says how the agent is installed (systemd, docker, kubernetes or unknown, from what it reports). For systemd (and unknown) command is the one-line command to run on the server as root: install.sh --update-options naming the options; options --update-options keeps when not given (projects, backup-commands, compliance-tools, plugin-relay, docker-restricted) are turned off by name only when the agent reports them on. It carries no key: --update-options needs none on an enrolled agent. flags are the agent flags (for docker, the compose.yaml command lines; unavailable are options that need the systemd service). Core is the public URL from Settings, else core, and must be HTTPS; with Core's own authority the command checks its digest first (pinnedAuthority). Changes nothing; audited (agent.options.command). The agent's options as it reports them are options on GET /api/agents (null for agents that do not report them).

        ``POST /api/agents/{id}/options-command`` · requires administrator.
        Body schema: ``AgentOptionsCommandInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/agents/{id}/options-command", {"id": id}), None, body)

    def wake_asynchronous_server(self, id: str) -> Any:
        """Wake an asynchronous server.

        Asks an asynchronous (Edge Async) server to stay connected after its next check-in; next is when that check-in is expected. Executions wake servers automatically.

        ``POST /api/agents/{id}/wake`` · requires operator or administrator.
        """
        return self.call("POST", self._path("/api/agents/{id}/wake", {"id": id}), None, None)

    def list_onboarding_key_metadata(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List onboarding-key metadata.

        Never returns stored key material.

        ``GET /api/agent-keys`` · requires administrator.
        """
        return self.call("GET", "/api/agent-keys", query, None)

    def create_onboarding_key(self, body: Any) -> Any:
        """Create an onboarding key.

        days 1–365; maxUses=0 means unlimited. Key is returned once.

        ``POST /api/agent-keys`` · requires administrator.
        Body schema: ``AgentKeyInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/agent-keys", None, body)

    def revoke_onboarding_key(self, id: str) -> Any:
        """Revoke an onboarding key.

        Enrolled servers remain enrolled.

        ``DELETE /api/agent-keys/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/agent-keys/{id}", {"id": id}), None, None)

    def create_agent_install_command(self, body: Any) -> Any:
        """Create an agent install command.

        Creates a single-use onboarding key (expiry hours 1–168, default 24) and returns the curl | sudo sh command that installs and enrols an agent on a Linux host with it. method is systemd (the binary is downloaded from Core), docker, or recovery: the agent runs in the foreground of a live system booted on a machine to restore bare-metal, tagged recovery, with a key valid 1–24 hours (default 4), and ipxe is a netboot script for a Debian live system (kernel and initrd addresses) that starts it. machineBackups adds -machine-backups (implies backups). uptime adds -uptime (the agent runs uptime checks for Status). backupCommands adds -backup-commands and pluginRelay -plugin-relay; projects, complianceTools and fileConnector (-file-connector nfs) need systemd. terminal needs systemd. hostScripts adds -host-scripts (Host Scripts, run as root unless the server is set up with --host-script-users) and needs systemd. New installs run with -docker-restricted (the agent refuses privileged containers, host paths and namespaces, devices, added capabilities, Docker plugins and image builds); dockerRestricted=false adds --no-docker-restricted to leave it off, as a build server or a container that mounts the Docker socket needs. It does not apply to recovery. Core is the public URL from Settings, else core, and must be HTTPS. The key is in the command, which is returned once. When public authorities do not trust Core's certificate, the command first fetches Core's authority from /agent/v1/ca.pem, accepts it only with its SHA-256 digest, and verifies the script, the agent download and the agent's connection against it (pinnedAuthority).

        ``POST /api/agents/install`` · requires administrator.
        Body schema: ``AgentInstallInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/agents/install", None, body)

    def list_saved_compose_stacks(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List saved Compose stacks.

        Definitions and saved environment may contain secrets.

        ``GET /api/stacks`` · requires administrator.
        """
        return self.call("GET", "/api/stacks", query, None)

    def create_or_import_stack(self, body: Any) -> Any:
        """Create or import a stack.

        import=true requires an existing project with the exact name. Saving does not deploy.

        ``POST /api/stacks`` · requires administrator.
        Body schema: ``StackInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/stacks", None, body)

    def update_compose_stack(self, id: str, body: Any) -> Any:
        """Update a Compose stack.

        Include current version when supplying configuration. Name/environment are immutable. Changing configuration.commands (Stack commands: per action deploy, update, pull, stop or down, mode compose or script with a command run in the working directory of a Stack of host files) needs an instance administrator acting as themselves who may write to the Server and deploy the Stack, and is audited (stack.commands) with the old and new commands and where they run. When the old or new configuration has a script action, changing workingDirectory, source, hostFiles or hostEnvFiles counts as changing the commands (403 otherwise).

        ``PUT /api/stacks/{id}`` · requires administrator.
        Body schema: ``StackInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/stacks/{id}", {"id": id}), None, body)

    def forget_compose_stack(self, id: str) -> Any:
        """Forget a Compose stack.

        Preserves running workloads and volumes.

        ``DELETE /api/stacks/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/stacks/{id}", {"id": id}), None, None)

    def queue_compose_action(self, id: str, action: str, body: Any = None) -> Any:
        """Queue a Compose action.

        Body is optional for older callers. services selects individual services for deploy/start/stop/pull. down is always whole-project and preserves volumes. deploy first asks each service's registry for its tag's digest and pulls only services whose image is missing or older (unreachable registries and failed pulls deploy the cached image; pinned digests and built images are never pulled), or every image with pull=true (Pull and Redeploy: every image is pulled again, so a moved tag such as latest gets its new image); local=true deploys from the images on the Server without pulling (Recreate after Pull Images). pull is Pull Images: it pulls every image of the Stack, or of the selected services, without recreating anything; its result (each service's image before and after and whether its containers need recreating) is at GET /api/stacks/{id}/pull and is the execution's result. Pull Images, Pull and Redeploy and Recreate are audited (stack.pull, stack.redeploy).

        ``POST /api/stacks/{id}/{action}`` · requires administrator.
        Body schema: ``StackRun`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/stacks/{id}/{action}", {"id": id, "action": action}), None, body)

    def read_stack_s_latest_pull_images_result(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Stack's latest Pull Images result.

        The newest Pull Images result, or the one of job=<execution>; null before the first pull. For each service: the image its containers run, the image its reference named before and after the pull (ID and registry digest), state (updated, current, built, pinned, missing or unknown) and recreate when its containers run another image than the one the reference now names. The last ten pulls of each Stack are kept.

        ``GET /api/stacks/{id}/pull`` · requires administrator.
        """
        return self.call("GET", self._path("/api/stacks/{id}/pull", {"id": id}), query, None)

    def set_git_stack_s_webhook_secret(self, id: str, body: Any) -> Any:
        """Set a Git Stack's webhook secret.

        Without a secret, generates one and returns it once; a custom secret (24–256 characters) is never returned. deploy and refresh are the webhook paths: /hooks/stack/{id}/deploy deploys a push to the Stack's branch at its commit (skipping the deployed commit unless Force Deploy is on), refresh records it. The setter becomes the actor for webhook runs.

        ``POST /api/stacks/{id}/webhook/secret`` · requires administrator.
        Body schema: ``StackWebhookSecretInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/stacks/{id}/webhook/secret", {"id": id}), None, body)

    def read_every_stack_s_state(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read every stack's state.

        For the list's filters: state is running, partial, stopped or unknown (the server did not answer within a few seconds, or may not be read), counted without ignored services, with the latest finished deploy (succeeded or failed). Lists each server's containers once.

        ``GET /api/stacks/status`` · requires administrator.
        """
        return self.call("GET", "/api/stacks/status", query, None)

    def adopt_git_stacks_running_directories(self, body: Any) -> Any:
        """Adopt Git Stacks' running directories.

        For each Git Stack without a working directory, reads the directory its containers run from (com.docker.compose.project.working_dir) and, with apply=true, records it as its working directory, so deploys keep relative bind mounts where they are. ids limits it to those Stacks. Outcomes: found (apply=false), set, unchanged, none (no containers) or failed.

        ``POST /api/stacks/working-directories`` · requires administrator.
        Body schema: ``AdoptDirectoriesInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/stacks/working-directories", None, body)

    def read_git_stack_s_commits_and_files(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Git Stack's commits and files.

        The commit deployed and the branch's latest (subject, author, time, a link on the Git host), how many commits behind the Stack is (unknown beyond 500 or off the branch), who deployed it and when, and its Compose and repository env files at both commits. Core fetches them with the repository's account and reuses them for a minute; fresh=true fetches again and records the latest commit. Env values are masked; reveal=true shows them to administrators (not through a permission) when Settings allow, and is audited. deployments are the last 10 deploy records, newest first; the newest carries its Compose files, env keys and the configuration docker compose config rendered on the Server before up, with values masked.

        ``GET /api/stacks/{id}/git`` · requires administrator.
        """
        return self.call("GET", self._path("/api/stacks/{id}/git", {"id": id}), query, None)

    def read_git_stack_s_drift(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Git Stack's drift.

        The last drift check (commits compared, the directory read on the Server, how far behind the branch the Stack is) and its open drift: behind, commit, files, env and unchecked items from the git-stack detector, images and services from the stack detector. Items within the grace period are pending (no finding yet). Env values are never included: env items name keys only.

        ``GET /api/stacks/{id}/drift`` · requires any role.
        """
        return self.call("GET", self._path("/api/stacks/{id}/drift", {"id": id}), query, None)

    def check_stack_for_drift_now(self, id: str) -> Any:
        """Check a Stack for drift now.

        Execution compliance.drift for the Stack (stack and git-stack detectors). The Server is read through its agent, read-only: tracked files as Git blob hashes, env values as HMACs.

        ``POST /api/stacks/{id}/drift/check`` · requires operator or administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/stacks/{id}/drift/check", {"id": id}), None, None)

    def diff_drifted_file(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Diff a drifted file.

        path (a file the repository tracks, or one of the Stack's env files) as in Git (against=deployed, the default, or head) and as on the Server, read on demand through the agent and audited. Env files are masked on both sides.

        ``GET /api/stacks/{id}/drift/file`` · requires administrator.
        """
        return self.call("GET", self._path("/api/stacks/{id}/drift/file", {"id": id}), query, None)

    def keep_files_changed_on_server(self, id: str, body: Any) -> Any:
        """Keep files changed on the Server.

        Reads the Server's versions of paths (files the deployed commit tracks; at most 50; never the Stack's env files) through the agent, commits them on a new branch and opens a merge or pull request into the Stack's branch with the repository's account, which needs a token. Nothing is committed to the Stack's branch itself. request is false when no request could be opened; url then links to where one can be opened by hand. Audited as stack.drift.propose.

        ``POST /api/stacks/{id}/drift/propose`` · requires administrator.
        Body schema: ``StackDriftPropose`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/stacks/{id}/drift/propose", {"id": id}), None, body)

    def read_stack_services_and_health(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read stack services and health.

        Observed containers only; ignored services do not affect aggregate health. digests=true adds each container's image registry digests.

        ``GET /api/stacks/{id}/services`` · requires administrator.
        """
        return self.call("GET", self._path("/api/stacks/{id}/services", {"id": id}), query, None)

    def read_where_stack_s_definition_comes_from(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read where a stack's definition comes from.

        mode is editor (edited in WeManageIt), host (files on the server) or git (a Git Stack; git has its repository, branch, run directory and the commits deployed and latest fetched). owner names the Resource Sync or Git repository deployment that manages the Compose project, with its repository, branch and path, whether a Git-only automation locks manual saves, and for syncs the last applied commit and whether the saved definition has drifted from what the sync applied.

        ``GET /api/stacks/{id}/source`` · requires administrator.
        """
        return self.call("GET", self._path("/api/stacks/{id}/source", {"id": id}), query, None)

    def suggest_stack_commands(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Suggest Stack commands.

        Reads the working directory of a Stack of host files on its Server (below WMI_STACK_DIRS, read-only, nothing is run) for scripts a project deploys and updates itself with: update.sh, upgrade.sh, deploy.sh, install.sh and Makefile targets update, upgrade and deploy, with a non-interactive flag only when the script parses it. project names a recognised project such as mailcow. Needs what changing Stack commands needs. 409 when the Stack has no working directory or its agent predates Stack commands.

        ``GET /api/stacks/{id}/commands`` · requires administrator.
        """
        return self.call("GET", self._path("/api/stacks/{id}/commands", {"id": id}), query, None)

    def read_compose_service_logs(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Compose service logs.

        Merges the logs of the stack's containers, or of one service, in time order like docker compose logs; each line starts with the container name and the newest tail lines are kept. Takes the container log query parameters; readable by the role chosen in Settings.

        ``GET /api/stacks/{id}/logs`` · requires any role.
        """
        return self.call("GET", self._path("/api/stacks/{id}/logs", {"id": id}), query, None)

    def discover_compose_projects(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Discover Compose projects.

        Uses engine Compose labels; excludes one-off containers. tool names Komodo, Portainer or Coolify when their labels show the project came from one.

        ``GET /api/environments/{id}/compose-projects`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/compose-projects", {"id": id}), query, None)

    def preview_taking_over_compose_project(self, id: str, project: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Preview taking over a Compose project.

        What Take Over would save for a Compose project running on the Server: its Compose files, env files and working directory read from its containers' labels (Portainer's paths mapped to its data on the host), the other tool it came from with a warning, or why it cannot be taken over (ready=false, reason).

        ``GET /api/environments/{id}/compose-projects/{project}/take-over`` · requires administrator.
        """
        return self.call("GET", self._path("/api/environments/{id}/compose-projects/{project}/take-over", {"id": id, "project": project}), query, None)

    def take_over_compose_project(self, id: str, project: str) -> Any:
        """Take over a Compose project.

        Saves a running Compose project as a Stack of its host files in place (same name, files, env files and working directory), without moving files or recreating containers. 409 when it is already a Stack or cannot be taken over. The Server must allow the working directory with WMI_STACK_DIRS before the Stack runs Compose.

        ``POST /api/environments/{id}/compose-projects/{project}/take-over`` · requires administrator.
        """
        return self.call("POST", self._path("/api/environments/{id}/compose-projects/{project}/take-over", {"id": id, "project": project}), None, None)

    def list_shared_configuration_values(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List shared configuration values.

        Secret values are never returned.

        ``GET /api/shared-values`` · requires administrator.
        """
        return self.call("GET", "/api/shared-values", query, None)

    def save_shared_configuration_value(self, name: str, body: Any) -> Any:
        """Save shared configuration value.

        Versioned create/update. Omit value to retain an existing secret.

        ``PUT /api/shared-values/{name}`` · requires administrator.
        Body schema: ``StackValueInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/shared-values/{name}", {"name": name}), None, body)

    def delete_shared_configuration_value(self, name: str, body: Any) -> Any:
        """Delete shared configuration value.

        Future deployments referencing a deleted value fail.

        ``DELETE /api/shared-values/{name}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/shared-values/{name}", {"name": name}), None, body)

    def list_shared_stack_values(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List shared stack values.

        Secret values are never returned.

        ``GET /api/stack-values`` · requires administrator.
        """
        return self.call("GET", "/api/stack-values", query, None)

    def create_or_update_shared_value(self, name: str, body: Any) -> Any:
        """Create or update a shared value.

        version=0 creates; updates require current version. Omit value to retain it; converting secret to plain requires a new value.

        ``PUT /api/stack-values/{name}`` · requires administrator.
        Body schema: ``StackValueInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/stack-values/{name}", {"name": name}), None, body)

    def delete_shared_value(self, name: str, body: Any) -> Any:
        """Delete a shared value.

        Accepted jobs retain resolved values; future submissions with unresolved bindings fail.

        ``DELETE /api/stack-values/{name}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/stack-values/{name}", {"name": name}), None, body)

    def list_git_accounts(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Git accounts.

        Credentials are omitted.

        ``GET /api/git/accounts`` · requires administrator.
        """
        return self.call("GET", "/api/git/accounts", query, None)

    def create_git_account(self, body: Any) -> Any:
        """Create a Git account.

        HTTPS server address; optional token and custom CA.

        ``POST /api/git/accounts`` · requires administrator.
        Body schema: ``GitAccountInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/git/accounts", None, body)

    def update_git_account(self, id: str, body: Any) -> Any:
        """Update a Git account.

        Omit token/ca to retain; empty string clears.

        ``PUT /api/git/accounts/{id}`` · requires administrator.
        Body schema: ``GitAccountInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/git/accounts/{id}", {"id": id}), None, body)

    def delete_git_account(self, id: str) -> Any:
        """Delete a Git account.

        Referenced accounts cannot be deleted: 409 lists the repositories using it in usages.

        ``DELETE /api/git/accounts/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/git/accounts/{id}", {"id": id}), None, None)

    def list_what_uses_git_account(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List what uses a Git account.

        The repositories that keep it from being deleted; items the caller may not view are counted in hidden.

        ``GET /api/git/accounts/{id}/usages`` · requires administrator.
        """
        return self.call("GET", self._path("/api/git/accounts/{id}/usages", {"id": id}), query, None)

    def list_git_repositories(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Git repositories.

        ``GET /api/git/repositories`` · requires administrator.
        """
        return self.call("GET", "/api/git/repositories", query, None)

    def create_git_repository(self, body: Any) -> Any:
        """Create a Git repository.

        repositoryFiles deploys with the commit's files in a project directory on the server, so relative bind mounts, env_file, configs, includes and build contexts resolve; it needs a server whose agent runs with -projects, or Core's local engine.

        ``POST /api/git/repositories`` · requires administrator.
        Body schema: ``Repository`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/git/repositories", None, body)

    def list_azure_connections(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Azure connections.

        Service principals for Azure Container Instances. Client secrets are never returned; hasSecret says one is saved.

        ``GET /api/aci/connections`` · requires any role.
        """
        return self.call("GET", "/api/aci/connections", query, None)

    def create_azure_connection(self, body: Any) -> Any:
        """Create an Azure connection.

        tenantId, clientId and subscriptionId (GUIDs), clientSecret (stored encrypted), and the default resourceGroup and location for new container groups. The service principal needs Contributor (or a custom role with Microsoft.ContainerInstance/*) on the resource groups used. Audited.

        ``POST /api/aci/connections`` · requires administrator.
        Body schema: ``AzureConnection`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/aci/connections", None, body)

    def update_azure_connection(self, id: str, body: Any) -> Any:
        """Update an Azure connection.

        Current version required. An empty clientSecret keeps the saved one.

        ``PUT /api/aci/connections/{id}`` · requires administrator.
        Body schema: ``AzureConnection`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/aci/connections/{id}", {"id": id}), None, body)

    def delete_azure_connection(self, id: str) -> Any:
        """Delete an Azure connection.

        Container groups in Azure are left alone.

        ``DELETE /api/aci/connections/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/aci/connections/{id}", {"id": id}), None, None)

    def check_azure_connection(self, id: str) -> Any:
        """Check an Azure connection.

        Signs in and lists container groups; ok is false with Azure's error otherwise.

        ``POST /api/aci/connections/{id}/check`` · requires administrator.
        """
        return self.call("POST", self._path("/api/aci/connections/{id}/check", {"id": id}), None, None)

    def list_container_groups(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List container groups.

        Every container group in the subscription, with state, address, ports and containers (image, CPU, memory, state, restarts).

        ``GET /api/aci/connections/{id}/groups`` · requires any role.
        """
        return self.call("GET", self._path("/api/aci/connections/{id}/groups", {"id": id}), query, None)

    def create_container_group(self, id: str, body: Any) -> Any:
        """Create a container group.

        name, resourceGroup and location (the connection's defaults when empty), restartPolicy (Always, OnFailure or Never), containers (name, image, cpu 0.1–4, memoryGb 0.1–16, ports, env, secrets as secure variables, command), public with an optional dnsLabel, and registry credentials. Tagged managed-by=wemanageit. 409 when the group exists; it is never replaced. Audited.

        ``POST /api/aci/connections/{id}/groups`` · requires administrator.
        Body schema: ``AzureGroupInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/aci/connections/{id}/groups", {"id": id}), None, body)

    def read_container_group(self, id: str, rg: str, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a container group.

        With its events.

        ``GET /api/aci/connections/{id}/groups/{rg}/{name}`` · requires any role.
        """
        return self.call("GET", self._path("/api/aci/connections/{id}/groups/{rg}/{name}", {"id": id, "rg": rg, "name": name}), query, None)

    def delete_container_group(self, id: str, rg: str, name: str) -> Any:
        """Delete a container group.

        Audited.

        ``DELETE /api/aci/connections/{id}/groups/{rg}/{name}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/aci/connections/{id}/groups/{rg}/{name}", {"id": id, "rg": rg, "name": name}), None, None)

    def start_stop_or_restart_container_group(self, id: str, rg: str, name: str, action: str) -> Any:
        """Start, stop or restart a container group.

        start, stop or restart. Azure applies it asynchronously; read the group for its state. Audited.

        ``POST /api/aci/connections/{id}/groups/{rg}/{name}/{action}`` · requires operator or administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/aci/connections/{id}/groups/{rg}/{name}/{action}", {"id": id, "rg": rg, "name": name, "action": action}), None, None)

    def read_container_group_s_logs(self, id: str, rg: str, name: str, container: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a container group's logs.

        tail lines (1–10000, default 200). Limited to the roles allowed to read logs in Settings.

        ``GET /api/aci/connections/{id}/groups/{rg}/{name}/containers/{container}/logs`` · requires any role.
        """
        return self.call("GET", self._path("/api/aci/connections/{id}/groups/{rg}/{name}/containers/{container}/logs", {"id": id, "rg": rg, "name": name, "container": container}), query, None)

    def update_git_repository(self, id: str, body: Any) -> Any:
        """Update a Git repository.

        Current version required. Saving clears its previous snapshot.

        ``PUT /api/git/repositories/{id}`` · requires administrator.
        Body schema: ``Repository`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/git/repositories/{id}", {"id": id}), None, body)

    def delete_git_repository(self, id: str) -> Any:
        """Delete a Git repository.

        Refused with 409 while anything uses it; the body lists them in usages.

        ``DELETE /api/git/repositories/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/git/repositories/{id}", {"id": id}), None, None)

    def list_what_uses_git_repository(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List what uses a Git repository.

        Stacks, Checkouts, Builds, Fleet Deployments, Resource Syncs, Git Webhooks and Websites that keep it from being deleted; items the caller may not view are counted in hidden.

        ``GET /api/git/repositories/{id}/usages`` · requires administrator.
        """
        return self.call("GET", self._path("/api/git/repositories/{id}/usages", {"id": id}), query, None)

    def move_what_uses_repository_to_another(self, body: Any) -> Any:
        """Move what uses a repository to another.

        Points Git Stacks (stacks) or everything that uses a repository (from) at the saved repository target. Without apply it is a preview: each Git Stack is ready, adjust (its Compose or env files are missing at its run directory on the branch it would follow; overrides set the branch and run directory per Stack) or blocked. With apply only ready items move, each audited as git.repository.move. Nothing is redeployed and no credential is copied. The deployed commit is kept when the target has it; otherwise needsDeploy. A target with the same remote (sameRemote) is a straight swap. unused lists source repositories nothing uses afterwards; they are never removed automatically. Needs write access to each item and read access to the target.

        ``POST /api/git/repository-moves`` · requires administrator.
        Body schema: ``GitRepositoryMove`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/git/repository-moves", None, body)

    def read_fetched_compose_snapshot(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a fetched Compose snapshot.

        May contain secrets.

        ``GET /api/git/repositories/{id}/snapshot`` · requires administrator.
        """
        return self.call("GET", self._path("/api/git/repositories/{id}/snapshot", {"id": id}), query, None)

    def rotate_git_webhook_secret(self, id: str) -> Any:
        """Rotate a Git webhook secret.

        Returned once; invalidates the previous secret.

        ``POST /api/git/repositories/{id}/webhook-secret`` · requires administrator.
        """
        return self.call("POST", self._path("/api/git/repositories/{id}/webhook-secret", {"id": id}), None, None)

    def convert_repository_deployment_to_git_stack(self, id: str, body: Any) -> Any:
        """Convert a repository deployment to a Git Stack.

        The saved Stack of the same Server and project is adopted (keeping its id, environment, shared values, arguments and update policy) or created. The repository keeps its source settings and webhook; its automation and deploy triggers move to the Stack. Nothing is deployed. Refused for repositories a Resource Sync manages.

        ``POST /api/git/repositories/{id}/convert`` · requires administrator.
        Body schema: ``GitConvertInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/git/repositories/{id}/convert", {"id": id}), None, body)

    def queue_git_sync_or_deployment(self, id: str, action: str) -> Any:
        """Queue Git sync or deployment.

        Resolves the current repository into an immutable accepted snapshot; no automatic retries.

        ``POST /api/git/repositories/{id}/{action}`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/git/repositories/{id}/{action}", {"id": id, "action": action}), None, None)

    def list_checkouts(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List checkouts.

        Git repositories checked out on agent-managed servers, with their scripts, variables (secrets included), last commit and sync time.

        ``GET /api/checkouts`` · requires administrator.
        """
        return self.call("GET", "/api/checkouts", query, None)

    def create_checkout(self, body: Any) -> Any:
        """Create a checkout.

        name is the directory under the agent's -checkouts directory. environmentId must be a server running the agent; or set builderId to run on a Builder whose servers all run the agent. Scripts up to 64 KiB; up to 64 variables (not WMI_*). Saving does not clone.

        ``POST /api/checkouts`` · requires administrator.
        Body schema: ``CheckoutInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/checkouts", None, body)

    def update_checkout(self, id: str, body: Any) -> Any:
        """Update a checkout.

        Current version required. Changing the name or server leaves the old copy in place and clones afresh on the next pull.

        ``PUT /api/checkouts/{id}`` · requires administrator.
        Body schema: ``CheckoutInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/checkouts/{id}", {"id": id}), None, body)

    def delete_checkout(self, id: str) -> Any:
        """Delete a checkout.

        Files stay on the server; queue remove first to delete them.

        ``DELETE /api/checkouts/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/checkouts/{id}", {"id": id}), None, None)

    def list_websites(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List websites.

        Administrators see every site; others see the sites they are members of. role is the caller's: admin, publisher or editor.

        ``GET /api/websites/sites`` · requires any role.
        """
        return self.call("GET", "/api/websites/sites", query, None)

    def connect_website(self, body: Any) -> Any:
        """Connect a website.

        repositoryId is a saved Git repository; branch defaults to the repository's. contentDir holds the site's content files (default src/content); assetDirs its images (default public). environmentId, container (a container or Compose service) and image (the repository CI pushes, tagged by commit, without a tag) describe where the site runs; a container that belongs to a Compose project is deployed through the project's saved stack. checkUrl (http or https) is fetched after each release runs and must answer below 400, or the release goes back; empty uses the first domain over HTTPS. Connecting changes nothing in the repository or the running site.

        ``POST /api/websites/sites`` · requires administrator.
        Body schema: ``WebsiteSiteInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/websites/sites", None, body)

    def read_website(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a website.

        Members and administrators; others receive 404.

        ``GET /api/websites/sites/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/websites/sites/{id}", {"id": id}), query, None)

    def update_website(self, id: str, body: Any) -> Any:
        """Update a website.

        Current version required; 409 when the site changed.

        ``PUT /api/websites/sites/{id}`` · requires administrator.
        Body schema: ``WebsiteSiteInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/websites/sites/{id}", {"id": id}), None, body)

    def disconnect_website(self, id: str) -> Any:
        """Disconnect a website.

        Removes the site and its members from WeManageIt. The repository and the running container are left as they are.

        ``DELETE /api/websites/sites/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/websites/sites/{id}", {"id": id}), None, None)

    def list_website_members(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List website members.

        Members and administrators. Editors edit content and assets and request review; publishers also approve and publish. Administrators hold every permission on every site.

        ``GET /api/websites/sites/{id}/members`` · requires any role.
        """
        return self.call("GET", self._path("/api/websites/sites/{id}/members", {"id": id}), query, None)

    def read_website_content(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read website content.

        Members and administrators. Reads every JSON file in the site's content directory at the head of its branch, with the commit read and an editor schema inferred from each file (text, longtext, number, boolean, url, image, enum, object, list or json) in document order. wmi.content.json in the content directory can set labels, types, enum options, help, record titles and read-only fields by pointer pattern, where * matches any list item. id and slug fields are read-only unless the schema sets readOnly false. source is the exact text. Files that are not valid JSON carry error. 502 when the repository cannot be read.

        ``GET /api/websites/sites/{id}/content`` · requires any role.
        """
        return self.call("GET", self._path("/api/websites/sites/{id}/content", {"id": id}), query, None)

    def read_website_draft(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the website draft.

        Members and administrators. The site's one shared draft: its base commit, the branch head now, the operations in order, the changed files with the draft applied (source is their exact text) and each change with the value it replaces. version 0 means there is no draft. 502 when the repository cannot be read.

        ``GET /api/websites/sites/{id}/draft`` · requires any role.
        """
        return self.call("GET", self._path("/api/websites/sites/{id}/draft", {"id": id}), query, None)

    def save_website_draft(self, id: str, body: Any) -> Any:
        """Save the website draft.

        Editors, publishers and administrators. Replaces the operations; version is the draft's current version (0 to start one) and baseCommit the commit they apply to. Each operation is set (replace a value or add an object member), insert (add a list item at an index or - to append) or remove, on a content file by JSON pointer, with an optional base: the value the editor saw (filled from the base commit when missing). Only the changed values' bytes are rewritten. At most 1000 operations. 400 for operations that do not apply; 409 when someone else saved first. Saving withdraws a review request or approval.

        ``PUT /api/websites/sites/{id}/draft`` · requires any role.
        Body schema: ``WebsiteDraftInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/websites/sites/{id}/draft", {"id": id}), None, body)

    def discard_website_draft(self, id: str) -> Any:
        """Discard the website draft.

        Editors, publishers and administrators. Nothing was published, so nothing else changes.

        ``DELETE /api/websites/sites/{id}/draft`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/websites/sites/{id}/draft", {"id": id}), None, None)

    def move_draft_to_branch_head(self, id: str, body: Any) -> Any:
        """Move the draft to the branch head.

        Reapplies the draft's operations to the current head of the site's branch. 409 when a changed value was also changed upstream, naming the change to discard or redo, or when someone else saved the draft first.

        ``POST /api/websites/sites/{id}/draft/rebase`` · requires any role.
        Body schema: ``WebsiteRebaseInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/websites/sites/{id}/draft/rebase", {"id": id}), None, body)

    def review_website_draft(self, id: str, body: Any) -> Any:
        """Review the website draft.

        action request (members, with an optional note), approve or reject (publishers and administrators; reject needs a note saying what to change) or withdraw. version is the draft version reviewed; 409 when the draft changed since, when nobody asked for a review, or when it is already waiting, approved or being published. Editing the draft afterwards withdraws a request or approval.

        ``POST /api/websites/sites/{id}/draft/review`` · requires any role.
        Body schema: ``WebsiteReviewInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/websites/sites/{id}/draft/review", {"id": id}), None, body)

    def publish_website_draft(self, id: str, body: Any) -> Any:
        """Publish the website draft.

        Publishers and administrators. Starts publishing in the background: the draft at version is applied to the current head of the site's branch and the changed content files are committed as one commit with message, authored by the caller; follow it on the release. A draft nobody approved is published as approved by the caller. The commit is refused, never forced, when an edited value changed upstream; the release then records the failure and the draft can be edited again. The draft cannot be edited while publishing; it is removed once committed. Returns the release ID. A publish interrupted by a restart fails with a note to check the branch history.

        ``POST /api/websites/sites/{id}/publish`` · requires any role.
        Body schema: ``WebsitePublishInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/websites/sites/{id}/publish", {"id": id}), None, body)

    def list_website_releases(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List website releases.

        Members and administrators. The 100 latest releases, newest first: state, commit, message, author, approver, the changes published, any error and the log of what publishing and deploying did. States: publishing, committed (no deployment target), waiting (for CI's image tagged with the commit: its 8- or 7-character short SHA or the full SHA), deploying, live (image and digest running, since deployedAt), replaced (by a later live release) and failed.

        ``GET /api/websites/sites/{id}/releases`` · requires any role.
        """
        return self.call("GET", self._path("/api/websites/sites/{id}/releases", {"id": id}), query, None)

    def deploy_website_release(self, id: str, release: str) -> Any:
        """Deploy a website release.

        Publishers and administrators. Deploys a committed release again: to retry a failed deployment or to go back to an earlier release. Waits up to 45 minutes for the image tagged with the release's commit, replaces the site's container with its configuration and that image (the previous one is kept until the new one runs), waits up to 90 seconds for it to run and pass its health check, and otherwise goes back to the image that ran before. 409 without a server, container and image, or while another release of the site is publishing or deploying.

        ``POST /api/websites/sites/{id}/releases/{release}/deploy`` · requires any role.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/websites/sites/{id}/releases/{release}/deploy", {"id": id, "release": release}), None, None)

    def list_website_images(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List website images.

        Members and administrators. Images (PNG, JPEG, GIF, WebP, AVIF, ICO, SVG) in the site's asset directories at the head of its branch, with their size, the URL the site serves them at (the asset directory is not part of it: public/images/a.png is /images/a.png), whether the draft replaces or adds them, and the content values that name them.

        ``GET /api/websites/sites/{id}/assets`` · requires any role.
        """
        return self.call("GET", self._path("/api/websites/sites/{id}/assets", {"id": id}), query, None)

    def read_website_image(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a website image.

        Members and administrators. path is the image's repository path; draft=1 serves the draft's replacement when there is one. Images are served inert (a sandboxing Content-Security-Policy and nosniff), so an SVG opened directly runs nothing.

        ``GET /api/websites/sites/{id}/assets/file`` · requires any role.
        """
        return self.call("GET", self._path("/api/websites/sites/{id}/assets/file", {"id": id}), query, None)

    def add_or_replace_website_image(self, id: str, body: Any) -> Any:
        """Add or replace a website image.

        Editors, publishers and administrators. The body is the image, up to 8 MiB, at path in one of the site's asset directories; its bytes must match its extension. The image joins the draft (starting one at the branch head when needed) and is committed when the draft is published, refused when the file changed on the branch since. At most 50 images per draft. Withdraws a review request or approval.

        ``PUT /api/websites/sites/{id}/assets/file`` · requires any role.
        Body schema: ``WebsiteImage`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/websites/sites/{id}/assets/file", {"id": id}), None, body)

    def keep_website_image_as_it_is(self, id: str) -> Any:
        """Keep a website image as it is.

        Editors, publishers and administrators. Removes path's replacement from the draft. 404 when the draft does not change it.

        ``DELETE /api/websites/sites/{id}/assets/file`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/websites/sites/{id}/assets/file", {"id": id}), None, None)

    def read_website_onboarding_report(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the website onboarding report.

        Members and administrators. Describes the head of the site's branch: framework, build command and package manager, Dockerfile base images, CI and whether it tags images with the commit, content files, schema, images and the deployment target, with findings (warn or info) such as images not tagged by commit, missing content files, placeholder text, overrides in use, duplicate record IDs and images that do not exist; content findings carry file and pointer. Stored per commit; refresh=1 rebuilds it.

        ``GET /api/websites/sites/{id}/report`` · requires any role.
        """
        return self.call("GET", self._path("/api/websites/sites/{id}/report", {"id": id}), query, None)

    def list_website_repository_files(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List website repository files.

        Administrators. Every file of the site's repository at the head of its branch (at most 5000) except the images in its asset directories, which are managed as assets, with its size and whether the draft changes it.

        ``GET /api/websites/sites/{id}/code`` · requires administrator.
        """
        return self.call("GET", self._path("/api/websites/sites/{id}/code", {"id": id}), query, None)

    def read_website_repository_file(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a website repository file.

        Administrators. path is a repository file; live is its text at the branch head and draft the draft's text when the draft changes it. content marks files in the content directory. 415 for binary files.

        ``GET /api/websites/sites/{id}/code/file`` · requires administrator.
        """
        return self.call("GET", self._path("/api/websites/sites/{id}/code/file", {"id": id}), query, None)

    def change_website_repository_file(self, id: str, body: Any) -> Any:
        """Change a website repository file.

        Administrators. content is the file's new text, up to 1 MiB; a new path adds a file. The change joins the draft and is committed when it is published, refused when the file changed on the branch since. Saving the original text removes the change. A content file changed in Content's forms cannot also be changed here (409), and images are replaced in Assets. Withdraws a review request or approval.

        ``PUT /api/websites/sites/{id}/code/file`` · requires administrator.
        Body schema: ``WebsiteCodeInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/websites/sites/{id}/code/file", {"id": id}), None, body)

    def discard_website_file_change(self, id: str) -> Any:
        """Discard a website file change.

        Administrators. Removes path's change from the draft. 404 when the draft does not change it.

        ``DELETE /api/websites/sites/{id}/code/file`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/websites/sites/{id}/code/file", {"id": id}), None, None)

    def list_content_extraction_proposals(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List content extraction proposals.

        Administrators. The 20 latest proposals, newest first. state is running, ready, failed or applied. files are the proposed files with their complete new text, the reason for each and whether it is new; sent lists the files Claude read, omitted those left out to stay within the request's size, and rejected the proposed files that were not kept and why.

        ``GET /api/websites/sites/{id}/extractions`` · requires administrator.
        """
        return self.call("GET", self._path("/api/websites/sites/{id}/extractions", {"id": id}), query, None)

    def propose_content_files_with_a_i(self, id: str) -> Any:
        """Propose content files with AI.

        Administrators. Starts a proposal in the background: the site's source files at the head of its branch (pages and components first, at most 120 files and 700 KiB; images, dependencies and build output are never sent) go to the Claude API with instructions to move hardcoded text, prices, links and image references into JSON files in the content directory without changing what the site shows, keeping discrepancies as fields ending in Override. Only files that were sent can change and new files are only created in the content directory; package.json never changes. Nothing changes until the proposal is added to the draft. 400 when extraction is off or has no API key; 409 while a proposal for the site is being written. A proposal interrupted by a restart fails.

        ``POST /api/websites/sites/{id}/extractions`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/websites/sites/{id}/extractions", {"id": id}), None, None)

    def add_proposal_to_website_draft(self, id: str, extraction: str) -> Any:
        """Add a proposal to the website draft.

        Administrators. Adds a ready proposal's files to the draft as code changes, to be reviewed and published like any other change. The draft must start from the commit the proposal read (409 otherwise: publish or discard the draft, or propose again), and content files the draft changes in Content's forms cannot be replaced (409). A proposal is added once.

        ``POST /api/websites/sites/{id}/extractions/{extraction}/apply`` · requires administrator.
        """
        return self.call("POST", self._path("/api/websites/sites/{id}/extractions/{extraction}/apply", {"id": id, "extraction": extraction}), None, None)

    def list_website_previews(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List website previews.

        Members and administrators. The 20 latest previews, newest first. state is building, starting, ready, failed or expired; step says what a building or starting preview is doing; log is its fetch, build and start output; url is set while it is ready.

        ``GET /api/websites/sites/{id}/previews`` · requires any role.
        """
        return self.call("GET", self._path("/api/websites/sites/{id}/previews", {"id": id}), query, None)

    def preview_website(self, id: str, body: Any) -> Any:
        """Preview a website.

        Editors, publishers and administrators. source live builds the deployed commit (the branch head before any release); draft builds the draft's base commit with its content, image and code changes. The site's Dockerfile is built on the preview server's agent (the site's server unless the connection names another; it must run the agent with -builds) without registry pushes, build secrets or the site's runtime settings, then run on an internal network with no route out, bounded memory and CPU and no published ports. 200 returns the same source already building or running, with its time extended. 409 when previews are off (no preview domain), the server has no agent, or there is no draft; 429 at 4 previews per site or 20 in all.

        ``POST /api/websites/sites/{id}/previews`` · requires any role.
        Body schema: ``WebsitePreviewInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/websites/sites/{id}/previews", {"id": id}), None, body)

    def stop_website_preview(self, id: str, preview: str) -> Any:
        """Stop a website preview.

        Editors, publishers and administrators. Removes the container and image; the preview's address answers 404 from then on.

        ``DELETE /api/websites/sites/{id}/previews/{preview}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/websites/sites/{id}/previews/{preview}", {"id": id, "preview": preview}), None, None)

    def read_website_preview_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read website preview settings.

        domain is the parent of every preview's host (p-<random>.<domain>); empty means previews are off. minutes is how long a preview runs once ready.

        ``GET /api/websites/preview-settings`` · requires administrator.
        """
        return self.call("GET", "/api/websites/preview-settings", query, None)

    def update_website_preview_settings(self, body: Any) -> Any:
        """Update website preview settings.

        domain must be a domain apart from WeManageIt's own address, with a wildcard DNS record (and certificate) pointing at WeManageIt. Only previews answer at its hosts: GET and HEAD, without cookies, under a sandboxing Content-Security-Policy. minutes is 10 to 1440 (default 60).

        ``PUT /api/websites/preview-settings`` · requires administrator.
        Body schema: ``WebsitePreviewSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/websites/preview-settings", None, body)

    def read_websites_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Websites settings.

        Content extraction through the Claude API: whether it is on, the model, the API address and whether an API key is set. The key is never returned.

        ``GET /api/websites/settings`` · requires administrator.
        """
        return self.call("GET", "/api/websites/settings", query, None)

    def update_websites_settings(self, body: Any) -> Any:
        """Update Websites settings.

        enabled, model (default claude-opus-5-5) and baseUrl (default https://api.anthropic.com, http or https). apiKey sets the key, which is stored encrypted and never returned; clearKey removes it; hasKey is ignored.

        ``PUT /api/websites/settings`` · requires administrator.
        Body schema: ``WebsiteAISettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/websites/settings", None, body)

    def list_your_dashboards(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List your dashboards.

        The caller's own dashboards, in their order, without their widgets. Dashboards are private to the person who made them.

        ``GET /api/dashboards`` · requires any role.
        """
        return self.call("GET", "/api/dashboards", query, None)

    def create_dashboard(self, body: Any) -> Any:
        """Create a dashboard.

        name (up to 60 characters), optional description, look, widgets (up to 150) and layouts. template (from GET /api/dashboards/templates) or from (the ID of one of your dashboards, to copy it) fills the widgets and layouts. Each person keeps up to 100 dashboards. slug is made from the name and is unique among your dashboards.

        ``POST /api/dashboards`` · requires any role.
        Body schema: ``DashboardInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/dashboards", None, body)

    def read_dashboard(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a dashboard.

        By ID or slug. Only the owner; others receive 404.

        ``GET /api/dashboards/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/dashboards/{id}", {"id": id}), query, None)

    def update_dashboard(self, id: str, body: Any) -> Any:
        """Update a dashboard.

        Replaces the name, description, look, widgets and layouts. Current version required; 409 when the dashboard changed elsewhere. Every widget's settings are checked against its type (GET /api/dashboards/widgets). layouts holds the lg layout (12 columns), which places every widget, and optionally xl, md, sm and xs layouts people arranged themselves; items are {i, x, y, w, h} in columns and rows.

        ``PUT /api/dashboards/{id}`` · requires any role.
        Body schema: ``DashboardInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/dashboards/{id}", {"id": id}), None, body)

    def delete_dashboard(self, id: str) -> Any:
        """Delete a dashboard.

        Only the owner.

        ``DELETE /api/dashboards/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/dashboards/{id}", {"id": id}), None, None)

    def reorder_your_dashboards(self, body: Any) -> Any:
        """Reorder your dashboards.

        ids lists the caller's dashboards in their new order.

        ``PUT /api/dashboards/order`` · requires any role.
        Body schema: ``DashboardOrder`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/dashboards/order", None, body)

    def read_your_dashboard_preferences(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read your dashboard preferences.

        defaultDashboardId is the dashboard the Dashboard area opens; startPage is overview or dashboard, the page WeManageIt opens after sign-in.

        ``GET /api/dashboards/preferences`` · requires any role.
        """
        return self.call("GET", "/api/dashboards/preferences", query, None)

    def update_your_dashboard_preferences(self, body: Any) -> Any:
        """Update your dashboard preferences.

        defaultDashboardId must be one of your dashboards, or empty; startPage overview or dashboard.

        ``PUT /api/dashboards/preferences`` · requires any role.
        Body schema: ``DashboardPreferences`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/dashboards/preferences", None, body)

    def list_dashboard_widgets(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List dashboard widgets.

        The widget types the caller may add, by category, with their smallest and default sizes in columns (of 12) and rows.

        ``GET /api/dashboards/widgets`` · requires any role.
        """
        return self.call("GET", "/api/dashboards/widgets", query, None)

    def list_dashboard_templates(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List dashboard templates.

        Starter dashboards, keeping only the widgets the caller may add.

        ``GET /api/dashboards/templates`` · requires any role.
        """
        return self.call("GET", "/api/dashboards/templates", query, None)

    def read_one_widget_s_data(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read one widget's data.

        For a widget being set up: type and config (its settings as JSON, up to 16 KiB). Each API read the widget needs is made as the caller, with the caller's permissions; keys holds each read's status and data or error.

        ``GET /api/dashboards/data`` · requires any role.
        """
        return self.call("GET", "/api/dashboards/data", query, None)

    def read_dashboard_s_data(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a dashboard's data.

        Every API read the dashboard's widgets need, each made once and as the caller, with the caller's permissions, so a widget shows only what the caller may see. widgets lists the reads each widget uses; widgets=<id,id> limits it to those widgets.

        ``GET /api/dashboards/{id}/data`` · requires any role.
        """
        return self.call("GET", self._path("/api/dashboards/{id}/data", {"id": id}), query, None)

    def list_dashboard_s_versions(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a dashboard's versions.

        Newest first, the last 50. Needs view.

        ``GET /api/dashboards/{id}/versions`` · requires any role.
        """
        return self.call("GET", self._path("/api/dashboards/{id}/versions", {"id": id}), query, None)

    def read_dashboard_version(self, id: str, version: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a dashboard version.

        With data. Needs view.

        ``GET /api/dashboards/{id}/versions/{version}`` · requires any role.
        """
        return self.call("GET", self._path("/api/dashboards/{id}/versions/{version}", {"id": id, "version": version}), query, None)

    def restore_dashboard_version(self, id: str, version: str) -> Any:
        """Restore a dashboard version.

        Saves it as a new version; the folder stays. Needs edit.

        ``POST /api/dashboards/{id}/versions/{version}/restore`` · requires any role.
        """
        return self.call("POST", self._path("/api/dashboards/{id}/versions/{version}/restore", {"id": id, "version": version}), None, None)

    def list_dashboard_playlists(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List dashboard playlists.

        Every playlist; playing one shows only the dashboards the caller may read.

        ``GET /api/dashboard-playlists`` · requires any role.
        """
        return self.call("GET", "/api/dashboard-playlists", query, None)

    def create_dashboard_playlist(self, body: Any) -> Any:
        """Create a dashboard playlist.

        Items are dashboard_by_uid or dashboard_by_tag (1 to 100); interval is 10s or longer, such as 5m. Audited.

        ``POST /api/dashboard-playlists`` · requires operator or administrator.
        Body schema: ``DashboardPlaylistInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/dashboard-playlists", None, body)

    def read_dashboard_playlist(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a dashboard playlist.

        By ID or uid.

        ``GET /api/dashboard-playlists/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/dashboard-playlists/{id}", {"id": id}), query, None)

    def change_dashboard_playlist(self, id: str, body: Any) -> Any:
        """Change a dashboard playlist.

        Audited.

        ``PUT /api/dashboard-playlists/{id}`` · requires operator or administrator.
        Body schema: ``DashboardPlaylistInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/dashboard-playlists/{id}", {"id": id}), None, body)

    def delete_dashboard_playlist(self, id: str) -> Any:
        """Delete a dashboard playlist.

        Audited.

        ``DELETE /api/dashboard-playlists/{id}`` · requires operator or administrator.
        """
        return self.call("DELETE", self._path("/api/dashboard-playlists/{id}", {"id": id}), None, None)

    def resolve_playlist_for_playing(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Resolve a playlist for playing.

        The playlist and its dashboards in order, only those the caller may read (checked in the query).

        ``GET /api/dashboard-playlists/{id}/dashboards`` · requires any role.
        """
        return self.call("GET", self._path("/api/dashboard-playlists/{id}/dashboards", {"id": id}), query, None)

    def list_dashboard_folders(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List dashboard folders.

        Folders the caller can access, with access view, edit or admin.

        ``GET /api/dashboard-folders`` · requires any role.
        """
        return self.call("GET", "/api/dashboard-folders", query, None)

    def create_dashboard_folder(self, body: Any) -> Any:
        """Create a dashboard folder.

        The creator owns it. parentId needs edit; 8 levels deep at most.

        ``POST /api/dashboard-folders`` · requires any role.
        Body schema: ``DashboardFolderInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/dashboard-folders", None, body)

    def update_dashboard_folder(self, id: str, body: Any) -> Any:
        """Update a dashboard folder.

        Rename or move; needs folder admin.

        ``PUT /api/dashboard-folders/{id}`` · requires any role.
        Body schema: ``DashboardFolderInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/dashboard-folders/{id}", {"id": id}), None, body)

    def delete_dashboard_folder(self, id: str) -> Any:
        """Delete a dashboard folder.

        Must be empty; needs folder admin.

        ``DELETE /api/dashboard-folders/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/dashboard-folders/{id}", {"id": id}), None, None)

    def read_folder_permissions(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read folder permissions.

        Needs folder admin.

        ``GET /api/dashboard-folders/{id}/permissions`` · requires any role.
        """
        return self.call("GET", self._path("/api/dashboard-folders/{id}/permissions", {"id": id}), query, None)

    def replace_folder_permissions(self, id: str, body: Any) -> Any:
        """Replace folder permissions.

        Up to 100 user or group entries with view, edit or admin, inherited by subfolders. Needs folder admin.

        ``PUT /api/dashboard-folders/{id}/permissions`` · requires any role.
        Body schema: ``DashboardFolderPermissions`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/dashboard-folders/{id}/permissions", {"id": id}), None, body)

    def list_library_panels(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List library panels.

        folderId=, q= and type= filter them.

        ``GET /api/dashboard-library-panels`` · requires any role.
        """
        return self.call("GET", "/api/dashboard-library-panels", query, None)

    def create_library_panel(self, body: Any) -> Any:
        """Create a library panel.

        A folder needs edit.

        ``POST /api/dashboard-library-panels`` · requires any role.
        Body schema: ``DashboardLibraryPanelInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/dashboard-library-panels", None, body)

    def read_library_panel(self, uid: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a library panel.

        Needs view on its folder.

        ``GET /api/dashboard-library-panels/{uid}`` · requires any role.
        """
        return self.call("GET", self._path("/api/dashboard-library-panels/{uid}", {"uid": uid}), query, None)

    def update_library_panel(self, uid: str, body: Any) -> Any:
        """Update a library panel.

        Version required; 409 when stale. Every dashboard that uses it shows the change.

        ``PUT /api/dashboard-library-panels/{uid}`` · requires any role.
        Body schema: ``DashboardLibraryPanelInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/dashboard-library-panels/{uid}", {"uid": uid}), None, body)

    def delete_library_panel(self, uid: str) -> Any:
        """Delete a library panel.

        409 while dashboards use it.

        ``DELETE /api/dashboard-library-panels/{uid}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/dashboard-library-panels/{uid}", {"uid": uid}), None, None)

    def list_dashboards_using_library_panel(self, uid: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List dashboards using a library panel.

        Only dashboards the caller can see are named.

        ``GET /api/dashboard-library-panels/{uid}/connections`` · requires any role.
        """
        return self.call("GET", self._path("/api/dashboard-library-panels/{uid}/connections", {"uid": uid}), query, None)

    def import_grafana_dashboard(self, body: Any) -> Any:
        """Import a Grafana dashboard.

        A Grafana dashboard JSON, or gnetId and revision when fetching from grafana.com is on. inputs map its data source inputs to local data sources. dryRun returns the plan and a per-panel report only.

        ``POST /api/dashboard-import/grafana`` · requires any role.
        Body schema: ``GrafanaImportInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/dashboard-import/grafana", None, body)

    def export_dashboard_as_grafana_j_s_o_n(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Export a dashboard as Grafana JSON.

        format=grafana. Needs view.

        ``GET /api/dashboards/{id}/export`` · requires any role.
        """
        return self.call("GET", self._path("/api/dashboards/{id}/export", {"id": id}), query, None)

    def list_alert_and_recording_rules(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List alert and recording rules.

        Rules with their group, state counts, health and last evaluation.

        ``GET /api/observe/rules`` · requires any role.
        """
        return self.call("GET", "/api/observe/rules", query, None)

    def create_rule(self, body: Any) -> Any:
        """Create a rule.

        Queries (Grafana-shaped, with relativeTimeRange), expressions (math, reduce, resample, threshold, classic conditions), the condition, pending period, keep firing for, no data and error states, labels and annotations. The rule evaluates with the environments its editor can read, recorded on save. Firing instances raise alerts of type observability_rule (key obs:<fingerprint>) unless a silence matches; Alerters and Incidents' rules take them from there.

        ``POST /api/observe/rules`` · requires operator or administrator.
        Body schema: ``ObserveRuleInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/rules", None, body)

    def preview_rule(self, body: Any) -> Any:
        """Preview a rule.

        Evaluates once without saving: instances with state and value, and the frames.

        ``POST /api/observe/rules/preview`` · requires operator or administrator.
        Body schema: ``ObserveRuleInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/rules/preview", None, body)

    def import_rules(self, body: Any) -> Any:
        """Import rules.

        A Prometheus rule file or Grafana alerting provisioning; dryRun returns the parsed rules and errors without saving.

        ``POST /api/observe/rules/import`` · requires operator or administrator.
        Body schema: ``ObserveRuleImport`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/rules/import", None, body)

    def create_rule_from_threshold(self, body: Any) -> Any:
        """Create a rule from a threshold.

        A query, a reducer and a threshold (gt, lt, ge, le, eq, ne) become a rule; used to migrate imported Zabbix triggers.

        ``POST /api/observe/rules/from-threshold`` · requires operator or administrator.
        Body schema: ``ObserveThresholdRule`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/rules/from-threshold", None, body)

    def read_rule(self, uid: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a rule.

        With its queries and state counts.

        ``GET /api/observe/rules/{uid}`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/rules/{uid}", {"uid": uid}), query, None)

    def update_rule(self, uid: str, body: Any) -> Any:
        """Update a rule.

        Current version required. SLO rules change through their SLO.

        ``PUT /api/observe/rules/{uid}`` · requires operator or administrator.
        Body schema: ``ObserveRuleInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/rules/{uid}", {"uid": uid}), None, body)

    def delete_rule(self, uid: str) -> Any:
        """Delete a rule.

        Resolves the alerts it raised.

        ``DELETE /api/observe/rules/{uid}`` · requires operator or administrator.
        """
        return self.call("DELETE", self._path("/api/observe/rules/{uid}", {"uid": uid}), None, None)

    def pause_rule(self, uid: str) -> Any:
        """Pause a rule.

        Stops evaluation and resolves the alerts it raised.

        ``POST /api/observe/rules/{uid}/pause`` · requires operator or administrator.
        """
        return self.call("POST", self._path("/api/observe/rules/{uid}/pause", {"uid": uid}), None, None)

    def resume_rule(self, uid: str) -> Any:
        """Resume a rule.

        Evaluation starts again at the next interval.

        ``POST /api/observe/rules/{uid}/resume`` · requires operator or administrator.
        """
        return self.call("POST", self._path("/api/observe/rules/{uid}/resume", {"uid": uid}), None, None)

    def read_rule_s_instances(self, uid: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a rule's instances.

        Each instance's labels, state, value, since and whether it is silenced.

        ``GET /api/observe/rules/{uid}/state`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/rules/{uid}/state", {"uid": uid}), query, None)

    def read_rule_s_state_history(self, uid: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a rule's state history.

        State changes of the last 30 days.

        ``GET /api/observe/rules/{uid}/history`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/rules/{uid}/history", {"uid": uid}), query, None)

    def list_silences(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List silences.

        Active, pending and expired silences.

        ``GET /api/observe/silences`` · requires any role.
        """
        return self.call("GET", "/api/observe/silences", query, None)

    def create_silence(self, body: Any) -> Any:
        """Create a silence.

        Label matchers (=, !=, =~, !~) and a time range; matching instances update their state but raise no alert.

        ``POST /api/observe/silences`` · requires operator or administrator.
        Body schema: ``ObserveSilenceInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/silences", None, body)

    def update_silence(self, id: str, body: Any) -> Any:
        """Update a silence.

        Change the matchers, end or comment.

        ``PUT /api/observe/silences/{id}`` · requires operator or administrator.
        Body schema: ``ObserveSilenceInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/silences/{id}", {"id": id}), None, body)

    def expire_silence(self, id: str) -> Any:
        """Expire a silence.

        It stops at once.

        ``DELETE /api/observe/silences/{id}`` · requires operator or administrator.
        """
        return self.call("DELETE", self._path("/api/observe/silences/{id}", {"id": id}), None, None)

    def read_notification_policy_tree(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the notification policy tree.

        The tree that routes firing alerts to Alerters by label. An empty root sends alerts to every matching Alerter.

        ``GET /api/observe/policies`` · requires any role.
        """
        return self.call("GET", "/api/observe/policies", query, None)

    def replace_notification_policy_tree(self, body: Any) -> Any:
        """Replace the notification policy tree.

        Send the version you read; a stale version gets 409. Provisioned trees are read-only.

        ``PUT /api/observe/policies`` · requires operator or administrator.
        Body schema: ``ObservePolicyTree`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/observe/policies", None, body)

    def test_where_alert_would_go(self, body: Any) -> Any:
        """Test where an alert would go.

        The policies that take an alert with these labels at the given time, and whether time intervals hold it back.

        ``POST /api/observe/policies/test`` · requires any role.
        Body schema: ``ObservePolicyTest`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/policies/test", None, body)

    def list_time_intervals(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List time intervals.

        Named times in Alertmanager format, with how many policies use each.

        ``GET /api/observe/time-intervals`` · requires any role.
        """
        return self.call("GET", "/api/observe/time-intervals", query, None)

    def create_time_interval(self, body: Any) -> Any:
        """Create a time interval.

        Name and intervals: times, weekdays, days_of_month, months, years and location.

        ``POST /api/observe/time-intervals`` · requires operator or administrator.
        Body schema: ``ObserveTimeInterval`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/time-intervals", None, body)

    def update_time_interval(self, id: str, body: Any) -> Any:
        """Update a time interval.

        Send the version you read. A time interval used by policies keeps its name.

        ``PUT /api/observe/time-intervals/{id}`` · requires operator or administrator.
        Body schema: ``ObserveTimeInterval`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/time-intervals/{id}", {"id": id}), None, body)

    def delete_time_interval(self, id: str) -> Any:
        """Delete a time interval.

        Refused while policies use it.

        ``DELETE /api/observe/time-intervals/{id}`` · requires operator or administrator.
        """
        return self.call("DELETE", self._path("/api/observe/time-intervals/{id}", {"id": id}), None, None)

    def plan_provisioning_bundle(self, body: Any) -> Any:
        """Plan a provisioning bundle.

        Reads a YAML or JSON bundle (alert rules, time intervals, the policy tree) and lists what applying it would change. Changes nothing.

        ``POST /api/observe/provisioning/plan`` · requires administrator.
        Body schema: ``ObserveProvisionInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/provisioning/plan", None, body)

    def apply_provisioning_bundle(self, body: Any) -> Any:
        """Apply a provisioning bundle.

        Applies a bundle as source (such as git:infra/observe). What it makes is read-only elsewhere; items the bundle drops are removed. Any conflict stops it with 409 before anything changes.

        ``POST /api/observe/provisioning/apply`` · requires administrator.
        Body schema: ``ObserveProvisionInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/provisioning/apply", None, body)

    def list_s_l_os(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List SLOs.

        Service level objectives with their targets and windows.

        ``GET /api/observe/slos`` · requires any role.
        """
        return self.call("GET", "/api/observe/slos", query, None)

    def create_s_l_o(self, body: Any) -> Any:
        """Create an SLO.

        A ratio (good and total) or threshold SLI, a target and a window of 7, 28 or 30 days. Recording rules and multi-window burn-rate alert rules are generated.

        ``POST /api/observe/slos`` · requires operator or administrator.
        Body schema: ``ObserveSLOInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/slos", None, body)

    def read_s_l_o(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an SLO.

        With its generated rules.

        ``GET /api/observe/slos/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/slos/{id}", {"id": id}), query, None)

    def update_s_l_o(self, id: str, body: Any) -> Any:
        """Update an SLO.

        Its generated rules are replaced.

        ``PUT /api/observe/slos/{id}`` · requires operator or administrator.
        Body schema: ``ObserveSLOInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/slos/{id}", {"id": id}), None, body)

    def delete_s_l_o(self, id: str) -> Any:
        """Delete an SLO.

        Its generated rules are removed.

        ``DELETE /api/observe/slos/{id}`` · requires operator or administrator.
        """
        return self.call("DELETE", self._path("/api/observe/slos/{id}", {"id": id}), None, None)

    def read_s_l_o_s_report(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an SLO's report.

        Achieved over the window, error budget remaining and burn rates over 1 h, 6 h, 1 d and 3 d.

        ``GET /api/observe/slos/{id}/report`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/slos/{id}/report", {"id": id}), query, None)

    def list_annotations(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List annotations.

        Native annotations in a range (from, to in ms), by dashboard or tags; those tied to a server need read on it.

        ``GET /api/observe/annotations`` · requires any role.
        """
        return self.call("GET", "/api/observe/annotations", query, None)

    def create_annotation(self, body: Any) -> Any:
        """Create an annotation.

        A point or region with text and tags, on a dashboard or for the organization (organization-wide needs alerting rights).

        ``POST /api/observe/annotations`` · requires any role.
        Body schema: ``ObserveAnnotationInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/annotations", None, body)

    def update_annotation(self, id: str, body: Any) -> Any:
        """Update an annotation.

        Its author or an operator.

        ``PUT /api/observe/annotations/{id}`` · requires any role.
        Body schema: ``ObserveAnnotationInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/annotations/{id}", {"id": id}), None, body)

    def delete_annotation(self, id: str) -> Any:
        """Delete an annotation.

        Its author or an operator.

        ``DELETE /api/observe/annotations/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/observe/annotations/{id}", {"id": id}), None, None)

    def list_correlations(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List correlations.

        Links from a field of one data source to a query of another.

        ``GET /api/observe/correlations`` · requires any role.
        """
        return self.call("GET", "/api/observe/correlations", query, None)

    def create_correlation(self, body: Any) -> Any:
        """Create a correlation.

        Source data source and field, target data source and query template, and transformations (regex, logfmt).

        ``POST /api/observe/correlations`` · requires administrator.
        Body schema: ``ObserveCorrelationInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/correlations", None, body)

    def update_correlation(self, id: str, body: Any) -> Any:
        """Update a correlation.

        Current version required.

        ``PUT /api/observe/correlations/{id}`` · requires administrator.
        Body schema: ``ObserveCorrelationInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/correlations/{id}", {"id": id}), None, body)

    def delete_correlation(self, id: str) -> Any:
        """Delete a correlation.

        Links that used it disappear.

        ``DELETE /api/observe/correlations/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/observe/correlations/{id}", {"id": id}), None, None)

    def run_observability_queries(self, body: Any) -> Any:
        """Run observability queries.

        Runs up to 26 queries (or a batch of up to 200 panels) against data sources the caller may query. WeManageIt metrics, logs and traces are cut to the caller's servers and workspaces by matchers added after parsing; external sources are queried with their own credentials, which are never returned. Variables, ad hoc filters and $__interval and friends are interpolated on the server. Send Accept: application/vnd.apache.arrow.stream for Arrow IPC frames. Budgets: 30 s, 10 000 series, 11 000 points per series. Identical queries (same source, text, step, range and scope) share one read, and a result is reused for a fifth of the shorter of its step and refreshMs (1 to 15 s); noCache reads afresh.

        ``POST /api/observe/query`` · requires any role.
        Body schema: ``ObserveQueryRequest`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/query", None, body)

    def stream_live_panels(self, body: Any) -> Any:
        """Stream live panels.

        Server-sent events for a refreshing view: the panels of a query batch (1 to 200, each with its own id) over a range that ends now, run every refreshMs (at least the instance's fastest refresh, 5 s by default). Events: open, replace (a panel's whole results), append (only the newest points of a time series query from WeManageIt's metrics, from a little before the last point sent) and end with the reason. The caller's access is applied on every run; the stream closes when the session ends or access is removed, after 30 minutes, and at most 4 are open per person. 409 when streams are turned off.

        ``POST /api/observe/stream`` · requires any role.
        Body schema: ``ObserveQueryRequest`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/stream", None, body)

    def follow_logs_live(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Follow logs live.

        Server-sent events: line (a log line) and end, for a LogQL log query over WeManageIt's logs (query=). Needs the logs permission on each server; at most 2 per person, 30 minutes each.

        ``GET /api/observe/tail`` · requires any role.
        """
        return self.call("GET", "/api/observe/tail", query, None)

    def read_trace(self, trace_id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a trace.

        The spans of one trace in WeManageIt's trace store that the caller may see, as a trace frame.

        ``GET /api/observe/traces/{traceId}`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/traces/{traceId}", {"traceId": trace_id}), query, None)

    def check_query(self, body: Any) -> Any:
        """Check a query.

        Parses a PromQL, LogQL or TraceQL query as the editors do: the problem with its position (byte offsets), and with format the query in its standard layout. Dashboard variables are allowed. Body up to 64 KiB.

        ``POST /api/observe/editor/check`` · requires any role.
        Body schema: ``ObserveEditorCheckInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/editor/check", None, body)

    def list_query_functions(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List query functions.

        language=promql, logql or traceql: the functions, aggregations, stages and operators with a signature and help text.

        ``GET /api/observe/editor/functions`` · requires any role.
        """
        return self.call("GET", "/api/observe/editor/functions", query, None)

    def list_saved_queries(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List saved queries.

        The query library: your saved queries and those shared with you (administrators see all). q= searches titles, descriptions and query text; datasource=, tag= and owner=me|shared filter.

        ``GET /api/observe/queries`` · requires any role.
        """
        return self.call("GET", "/api/observe/queries", query, None)

    def save_query(self, body: Any) -> Any:
        """Save a query.

        Title, description, data source, the queries (up to 26 JSON objects) and tags. At most 1,000 per person; body up to 256 KiB.

        ``POST /api/observe/queries`` · requires any role.
        Body schema: ``ObserveSavedQueryInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/queries", None, body)

    def get_saved_query(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Get a saved query.

        Only a query you own, one shared with you or your groups, or any as an administrator; otherwise 404.

        ``GET /api/observe/queries/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/queries/{id}", {"id": id}), query, None)

    def update_saved_query(self, id: str, body: Any) -> Any:
        """Update a saved query.

        Owner, an edit share or an administrator. Current version required (409 when it changed).

        ``PUT /api/observe/queries/{id}`` · requires any role.
        Body schema: ``ObserveSavedQueryInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/queries/{id}", {"id": id}), None, body)

    def delete_saved_query(self, id: str) -> Any:
        """Delete a saved query.

        Owner or an administrator; its shares go with it.

        ``DELETE /api/observe/queries/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/observe/queries/{id}", {"id": id}), None, None)

    def list_saved_query_s_shares(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a saved query's shares.

        Owner or an administrator.

        ``GET /api/observe/queries/{id}/shares`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/queries/{id}/shares", {"id": id}), query, None)

    def replace_saved_query_s_shares(self, id: str, body: Any) -> Any:
        """Replace a saved query's shares.

        Owner or an administrator. Each share is user:<id> or group:<id>, to view or (canEdit) to edit; at most 100.

        ``PUT /api/observe/queries/{id}/shares`` · requires any role.
        Body schema: ``ObserveSavedQueryShares`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/queries/{id}/shares", {"id": id}), None, body)

    def list_your_query_history(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List your query history.

        Queries you ran in Explore, starred first (q= filters). Unstarred entries are kept 14 days.

        ``GET /api/observe/history`` · requires any role.
        """
        return self.call("GET", "/api/observe/history", query, None)

    def save_query_to_your_history(self, body: Any) -> Any:
        """Save a query to your history.

        datasource and queries (as run).

        ``POST /api/observe/history`` · requires any role.
        Body schema: ``ObserveHistoryInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/history", None, body)

    def star_or_comment_history_entry(self, id: str, body: Any) -> Any:
        """Star or comment a history entry.

        starred and comment (up to 500 characters).

        ``PUT /api/observe/history/{id}`` · requires any role.
        Body schema: ``ObserveHistoryUpdate`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/history/{id}", {"id": id}), None, body)

    def delete_history_entry(self, id: str) -> Any:
        """Delete a history entry.

        Only your own.

        ``DELETE /api/observe/history/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/observe/history/{id}", {"id": id}), None, None)

    def list_data_source_kinds(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List data source kinds.

        Built-in and external kinds with their capabilities, query language, credential fields and settings.

        ``GET /api/observe/datasource-kinds`` · requires any role.
        """
        return self.call("GET", "/api/observe/datasource-kinds", query, None)

    def list_data_sources(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List data sources.

        Built-in sources and those the caller may query. Credentials appear only as has-flags in secrets; non-administrators do not see addresses or access lists.

        ``GET /api/observe/datasources`` · requires any role.
        """
        return self.call("GET", "/api/observe/datasources", query, None)

    def add_data_source(self, body: Any) -> Any:
        """Add a data source.

        Needs observability administration. Credentials are sealed and never returned. Addresses go through the outbound guard: private addresses only with allowPrivate, metadata addresses never. Credentials, allowPrivate, viaAgent and a plugin connection link need a recent step-up sign-in.

        ``POST /api/observe/datasources`` · requires administrator.
        Body schema: ``ObserveDatasourceInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/datasources", None, body)

    def read_data_source(self, uid: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a data source.

        404 when the caller may not query it.

        ``GET /api/observe/datasources/{uid}`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/datasources/{uid}", {"uid": uid}), query, None)

    def update_data_source(self, uid: str, body: Any) -> Any:
        """Update a data source.

        Current version required (409 otherwise). An empty secret keeps the stored value; null removes it. Provisioned sources are changed where they are provisioned.

        ``PUT /api/observe/datasources/{uid}`` · requires administrator.
        Body schema: ``ObserveDatasourceInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/datasources/{uid}", {"uid": uid}), None, body)

    def delete_data_source(self, uid: str) -> Any:
        """Delete a data source.

        Panels that use it then show an error.

        ``DELETE /api/observe/datasources/{uid}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/observe/datasources/{uid}", {"uid": uid}), None, None)

    def test_data_source(self, uid: str) -> Any:
        """Test a data source.

        Runs the health check now and records it.

        ``POST /api/observe/datasources/{uid}/test`` · requires administrator.
        """
        return self.call("POST", self._path("/api/observe/datasources/{uid}/test", {"uid": uid}), None, None)

    def read_data_source_metadata(self, uid: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read data source metadata.

        For query editors and variables: what= metrics, labels, values (label=), services, tables and the like, with match= and q= filters; cut to the caller's scope.

        ``GET /api/observe/datasources/{uid}/metadata`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/datasources/{uid}/metadata", {"uid": uid}), query, None)

    def read_observability_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read observability settings.

        Whether it is on and the retention; administrators also see budgets and storage engines.

        ``GET /api/observe/settings`` · requires any role.
        """
        return self.call("GET", "/api/observe/settings", query, None)

    def update_observability_settings(self, body: Any) -> Any:
        """Update observability settings.

        Retention in days (raw 15, 5-minute 90, hourly 400, logs 7 and traces 3 by default), budgets, the agent log default (errors), grafana.com fetching, Core's own metrics and traces, and live updates (live: the default collection interval, 5 to 300 s, 15 by default; the fastest refresh people may choose, 5 s by default; whether panels stream). Current version required. Storage engines change through /storage/backends.

        ``PUT /api/observe/settings`` · requires administrator.
        Body schema: ``ObserveSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/observe/settings", None, body)

    def read_telemetry_storage(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read telemetry storage.

        Sizes, active series, counters (including shared query reads and open panel streams), whether pg_trgm is available, the thresholds for moving to an optional engine with a recommendation, installed engine add-ons, data freshness per ingest path (p50 and p95 seconds from a sample's timestamp to arrival) and the samples per second each collection interval would write.

        ``GET /api/observe/storage`` · requires administrator.
        """
        return self.call("GET", "/api/observe/storage", query, None)

    def choose_storage_engine(self, signal: str, body: Any) -> Any:
        """Choose a storage engine.

        signal is metrics, logs or traces; kind postgres, victoriametrics, victorialogs, jaeger or victoriatraces (experimental: true required). An installed add-on can be named instead of a URL. migrate copies history while writing to both. Needs a recent step-up sign-in.

        ``POST /api/observe/storage/backends/{signal}`` · requires administrator.
        Body schema: ``ObserveBackendInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/observe/storage/backends/{signal}", {"signal": signal}), None, body)

    def read_series_cardinality(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read series cardinality.

        Active series by metric and distinct values by label for the last hour (metric= narrows it).

        ``GET /api/observe/cardinality`` · requires administrator.
        """
        return self.call("GET", "/api/observe/cardinality", query, None)

    def list_ingest_tokens(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List ingest tokens.

        Tokens for OTLP, remote write and text import, without their values.

        ``GET /api/observe/ingest-tokens`` · requires administrator.
        """
        return self.call("GET", "/api/observe/ingest-tokens", query, None)

    def create_ingest_token(self, body: Any) -> Any:
        """Create an ingest token.

        Needs a recent step-up sign-in. The token is shown once and stored hashed. Data sent with it is labelled with its server and workspace whatever the payload says.

        ``POST /api/observe/ingest-tokens`` · requires administrator.
        Body schema: ``ObserveIngestTokenInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/ingest-tokens", None, body)

    def revoke_ingest_token(self, id: str) -> Any:
        """Revoke an ingest token.

        Takes effect within 5 seconds on every Core.

        ``DELETE /api/observe/ingest-tokens/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/observe/ingest-tokens/{id}", {"id": id}), None, None)

    def read_ingestion_statistics(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read ingestion statistics.

        Samples, lines and spans written and dropped, active series by sender, and per push protocol (pushes) the requests, accepted, rejected and dropped values since Core started.

        ``GET /api/observe/ingest/stats`` · requires administrator.
        """
        return self.call("GET", "/api/observe/ingest/stats", query, None)

    def list_ingest_sources(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List ingest sources.

        Push sources (Loki, InfluxDB line protocol, Elasticsearch bulk, HTTP endpoints) and the Alloy Gateway's StatsD and Graphite listener definitions, each with its token, mapping, relabelling, limits and counters since Core started (requests, accepted, rejected, dropped, the last 10 rejections); core is the address senders use, templates the ready-made HTTP mappings. Signing secrets are never returned.

        ``GET /api/observe/ingest-sources`` · requires administrator.
        """
        return self.call("GET", "/api/observe/ingest-sources", query, None)

    def add_ingest_source(self, body: Any) -> Any:
        """Add an ingest source.

        protocol is loki, influx, elastic, http, statsd or graphite. Name a live token (tokenId) or ask for a new one (newToken, which needs a recent step-up sign-in and is shown once). An http endpoint needs a slug (its URL is /ingest/v1/http/<slug>) and a mapping; a listener's token must be bound to a server or workspace, and a listener starts turned off. Audited.

        ``POST /api/observe/ingest-sources`` · requires administrator.
        Body schema: ``ObserveIngestSourceInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/ingest-sources", None, body)

    def update_ingest_source(self, id: str, body: Any) -> Any:
        """Update an ingest source.

        Current version required (409 otherwise). The protocol cannot change. signingSecret replaces the HTTP endpoint's secret; clearSigningSecret removes it. Takes effect within 5 seconds. Audited.

        ``PUT /api/observe/ingest-sources/{id}`` · requires administrator.
        Body schema: ``ObserveIngestSourceInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/ingest-sources/{id}", {"id": id}), None, body)

    def remove_ingest_source(self, id: str) -> Any:
        """Remove an ingest source.

        The token stays; pushes with it use the protocol's defaults again. A listener's gateway tokens are revoked. Audited.

        ``DELETE /api/observe/ingest-sources/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/observe/ingest-sources/{id}", {"id": id}), None, None)

    def preview_ingest_source(self, body: Any) -> Any:
        """Preview an ingest source.

        Maps a pasted sample (up to 1 MiB) with a protocol's settings and shows what would be stored (rows, at most 100) and what would be rejected and why, without storing anything. For StatsD and Graphite, lines shows each line's metric, labels and template.

        ``POST /api/observe/ingest-sources/preview`` · requires administrator.
        Body schema: ``ObserveIngestPreviewInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/ingest-sources/preview", None, body)

    def send_test_data_to_ingest_source(self, id: str, body: Any) -> Any:
        """Send test data to an ingest source.

        Stores a sample through the source's own path and token: the body given (for an HTTP endpoint, its sample or a CSV file to upload once) or a built-in sample stamped now. Returns what arrived and what was rejected. StatsD and Graphite arrive at the gateway, so for them it only maps the sample. Audited.

        ``POST /api/observe/ingest-sources/{id}/test`` · requires administrator.
        Body schema: ``ObserveIngestTestInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/observe/ingest-sources/{id}/test", {"id": id}), None, body)

    def write_telemetry(self, body: Any) -> Any:
        """Write telemetry.

        For Actions, Procedures and Flows (wmi.writeTelemetry, the Write to Observe node): up to 1000 metrics and 1000 log lines, written with the caller's identity. environmentId names a server the caller may change (write access), and the data is labelled with it and wmi_source=automation; without one the data is instance-level and needs an administrator. Reserved labels are refused per item.

        ``POST /api/observe/write`` · requires any role.
        Body schema: ``ObserveWriteInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/write", None, body)

    def list_collectors(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List collectors.

        Installed collector add-ons (the Alloy Gateway) with their state, the version and configuration they report, memory, and per-signal throughput from their own metrics; grpc says whether OTLP over gRPC at Core's address reaches one.

        ``GET /api/observe/collectors`` · requires administrator.
        """
        return self.call("GET", "/api/observe/collectors", query, None)

    def read_collector_s_configuration(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a collector's configuration.

        The Alloy configuration Core rendered for an installed collector, with its SHA-256. It holds no secrets: the token and Core's authority come from the environment.

        ``GET /api/observe/collectors/{id}/config`` · requires administrator.
        """
        return self.call("GET", self._path("/api/observe/collectors/{id}/config", {"id": id}), query, None)

    def render_collector_configuration(self, body: Any) -> Any:
        """Render collector configuration.

        Configuration for a collector you run yourself: Grafana Alloy (alloy) or the OpenTelemetry Collector (otelcol), sending the chosen signals, and optionally syslog, to Core with the token in WMI_INGEST_TOKEN.

        ``POST /api/observe/collectors/render`` · requires administrator.
        Body schema: ``ObserveCollectorRender`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/collectors/render", None, body)

    def read_profiling_status(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read profiling status.

        The Pyroscope add-on in use as the profile store, the Alloy Gateways (administrators; profiles false means reinstall it to collect Core's own profiles) and the Alloy Profilers on Servers the caller reaches.

        ``GET /api/observe/profiles/status`` · requires any role.
        """
        return self.call("GET", "/api/observe/profiles/status", query, None)

    def list_profile_types(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List profile types.

        Profile types seen from= to= (now-1h to now by default; at most 7 days), CPU first. 404 while no Pyroscope add-on is in use.

        ``GET /api/observe/profiles/types`` · requires any role.
        """
        return self.call("GET", "/api/observe/profiles/types", query, None)

    def list_profile_label_names(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List profile label names.

        Label names of the profiles the caller may read, narrowed by selector= (a label selector such as {service_name="api"}).

        ``GET /api/observe/profiles/labels`` · requires any role.
        """
        return self.call("GET", "/api/observe/profiles/labels", query, None)

    def list_profile_label_values(self, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List profile label values.

        Values of one label, narrowed by selector=.

        ``GET /api/observe/profiles/labels/{name}/values`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/profiles/labels/{name}/values", {"name": name}), query, None)

    def read_flame_graph(self, body: Any) -> Any:
        """Read a flame graph.

        Merges the profiles of one type over a range (at most 7 days) into a flame graph: nodes in depth-first order with their level, total and self. spans (16 hexadecimal characters each, at most 100) narrows to those spans. Core adds the caller's Server scope; profiles that name no Server are for administrators.

        ``POST /api/observe/profiles/flamegraph`` · requires any role.
        Body schema: ``ObserveProfileQuery`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/profiles/flamegraph", None, body)

    def compare_two_ranges_of_profiles(self, body: Any) -> Any:
        """Compare two ranges of profiles.

        One profile type, a baseline and a comparison (selector, from, to each): total and self are the baseline, totalRight and selfRight the comparison.

        ``POST /api/observe/profiles/diff`` · requires any role.
        Body schema: ``ObserveProfileDiffInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/profiles/diff", None, body)

    def read_profile_totals_over_time(self, body: Any) -> Any:
        """Read profile totals over time.

        The profile type's total per step (about 300 points), per label set when groupBy (up to 5 labels) is given.

        ``POST /api/observe/profiles/series`` · requires any role.
        Body schema: ``ObserveProfileQuery`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/profiles/series", None, body)

    def list_profile_targets(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Profile Targets.

        Go pprof endpoints the Alloy Gateway scrapes.

        ``GET /api/observe/profiles/targets`` · requires administrator.
        """
        return self.call("GET", "/api/observe/profiles/targets", query, None)

    def add_profile_target(self, body: Any) -> Any:
        """Add a Profile Target.

        service (service_name), url (http or https, host and port, optional path prefix before /debug/pprof), environmentId (the Server its profiles are labelled with; empty keeps them for administrators) and enabled. The Gateway picks it up within 30 seconds. Audited.

        ``POST /api/observe/profiles/targets`` · requires administrator.
        Body schema: ``ObserveProfileTargetInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/profiles/targets", None, body)

    def update_profile_target(self, id: str, body: Any) -> Any:
        """Update a Profile Target.

        Current version required (409 otherwise). Audited.

        ``PUT /api/observe/profiles/targets/{id}`` · requires administrator.
        Body schema: ``ObserveProfileTargetInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/profiles/targets/{id}", {"id": id}), None, body)

    def remove_profile_target(self, id: str) -> Any:
        """Remove a Profile Target.

        Stops scraping it; profiles already kept stay until the store's retention removes them. Audited.

        ``DELETE /api/observe/profiles/targets/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/observe/profiles/targets/{id}", {"id": id}), None, None)

    def list_agent_log_collection(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List agent log collection.

        Per server the caller may see: mode (all, errors or off; errors by default), sources, allowed paths, redaction and the metrics interval (0 follows the instance default; effectiveIntervalSeconds is what the agent uses), with the server's active series.

        ``GET /api/observe/agent-logs`` · requires any role.
        """
        return self.call("GET", "/api/observe/agent-logs", query, None)

    def set_server_s_log_collection(self, environment_id: str, body: Any) -> Any:
        """Set a server's log collection.

        Needs write access to the server. File sources must be under allowed paths; secret files are never readable.

        ``PUT /api/observe/agent-logs/{environmentId}`` · requires any role.
        Body schema: ``ObserveAgentLogs`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/agent-logs/{environmentId}", {"environmentId": environment_id}), None, body)

    def list_scrape_jobs(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List scrape jobs.

        Prometheus scrape jobs run by Core or by an agent, with their last result, effective interval (an interval of 0 follows the instance default) and active series.

        ``GET /api/observe/scrape-jobs`` · requires administrator.
        """
        return self.call("GET", "/api/observe/scrape-jobs", query, None)

    def create_scrape_job(self, body: Any) -> Any:
        """Create a scrape job.

        Targets are host:port; Core-side targets go through the outbound guard. Credentials and allowPrivate need a recent step-up sign-in.

        ``POST /api/observe/scrape-jobs`` · requires administrator.
        Body schema: ``ObserveScrapeJobInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/scrape-jobs", None, body)

    def update_scrape_job(self, id: str, body: Any) -> Any:
        """Update a scrape job.

        Current version required.

        ``PUT /api/observe/scrape-jobs/{id}`` · requires administrator.
        Body schema: ``ObserveScrapeJobInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/scrape-jobs/{id}", {"id": id}), None, body)

    def delete_scrape_job(self, id: str) -> Any:
        """Delete a scrape job.

        Removes the job; its stored series stay until retention.

        ``DELETE /api/observe/scrape-jobs/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/observe/scrape-jobs/{id}", {"id": id}), None, None)

    def read_scrape_targets(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read scrape targets.

        Each target's last scrape on this Core.

        ``GET /api/observe/scrape-jobs/{id}/targets`` · requires administrator.
        """
        return self.call("GET", self._path("/api/observe/scrape-jobs/{id}/targets", {"id": id}), query, None)

    def list_snapshots(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List snapshots.

        Your snapshots (all for administrators) that have not expired.

        ``GET /api/observe/snapshots`` · requires any role.
        """
        return self.call("GET", "/api/observe/snapshots", query, None)

    def create_snapshot(self, body: Any) -> Any:
        """Create a snapshot.

        Stores the data you see now; any signed-in person with the link can read it until it expires (at most 30 days). acknowledgeDataSharing must be true.

        ``POST /api/observe/snapshots`` · requires any role.
        Body schema: ``ObserveSnapshotInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/snapshots", None, body)

    def read_snapshot(self, key: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a snapshot.

        Signed-in users only.

        ``GET /api/observe/snapshots/{key}`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/snapshots/{key}", {"key": key}), query, None)

    def delete_snapshot(self, id: str) -> Any:
        """Delete a snapshot.

        Its creator or an administrator.

        ``DELETE /api/observe/snapshots/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/observe/snapshots/{id}", {"id": id}), None, None)

    def list_public_dashboard_links(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List public dashboard links.

        Whether public dashboards are on (enabled) and links: with dashboard=<id>, all of that dashboard's links for its administrators, else your own; without, all for administrators, else your own.

        ``GET /api/observe/public-dashboards`` · requires any role.
        """
        return self.call("GET", "/api/observe/public-dashboards", query, None)

    def make_public_dashboard_link(self, body: Any) -> Any:
        """Make a public dashboard link.

        403 unless an administrator allowed public dashboards and you administer the dashboard. acknowledgePublic must be true. The key is returned once and stored as a digest. Body up to 64 KiB. The page is /public/dashboards/{key}; its data is read without a session from /public/api/dashboards/{key} and /public/api/dashboards/{key}/data?range=&var-<name>=.

        ``POST /api/observe/public-dashboards`` · requires any role.
        Body schema: ``ObservePublicLinkInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/public-dashboards", None, body)

    def read_rendering_status(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read rendering status.

        installed: a Renderer add-on is running; enabled: an administrator allowed PNG and PDF rendering.

        ``GET /api/observe/render/status`` · requires any role.
        """
        return self.call("GET", "/api/observe/render/status", query, None)

    def draw_dashboard_or_panel_as_p_n_g_or_p_d_f(self, body: Any) -> Any:
        """Draw a dashboard or panel as PNG or PDF.

        Returns image/png or application/pdf. 403 when rendering is off, 404 when you cannot see the dashboard, 503 without a running Renderer add-on or Core public address, 429 while two drawings run. Width 320–3840, height 200–4320, rangeSeconds 60–7776000; at most 30 s and 20 MiB. The browser may fetch only Core, with a one-minute credential for this job; data is read as you.

        ``POST /api/observe/render`` · requires any role.
        Body schema: ``ObserveRenderInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/render", None, body)

    def revoke_public_dashboard_link(self, id: str) -> Any:
        """Revoke a public dashboard link.

        Its creator, the dashboard's administrators or an administrator; it stops at once.

        ``POST /api/observe/public-dashboards/{id}/revoke`` · requires any role.
        """
        return self.call("POST", self._path("/api/observe/public-dashboards/{id}/revoke", {"id": id}), None, None)

    def list_scheduled_reports(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List scheduled reports.

        Your reports (all for administrators); dashboard= narrows them.

        ``GET /api/observe/reports`` · requires any role.
        """
        return self.call("GET", "/api/observe/reports", query, None)

    def create_scheduled_report(self, body: Any) -> Any:
        """Create a scheduled report.

        A link to a snapshot of the dashboard and CSV of chosen panels, sent to Alerters on a schedule (hourly, daily HH:MM or weekly DAY HH:MM, UTC). The report runs with your access.

        ``POST /api/observe/reports`` · requires any role.
        Body schema: ``ObserveReport`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/observe/reports", None, body)

    def update_scheduled_report(self, id: str, body: Any) -> Any:
        """Update a scheduled report.

        Current version required.

        ``PUT /api/observe/reports/{id}`` · requires any role.
        Body schema: ``ObserveReport`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/observe/reports/{id}", {"id": id}), None, body)

    def delete_scheduled_report(self, id: str) -> Any:
        """Delete a scheduled report.

        Its creator or an administrator.

        ``DELETE /api/observe/reports/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/observe/reports/{id}", {"id": id}), None, None)

    def run_report_now(self, id: str) -> Any:
        """Run a report now.

        Returns the snapshot link.

        ``POST /api/observe/reports/{id}/run`` · requires any role.
        """
        return self.call("POST", self._path("/api/observe/reports/{id}/run", {"id": id}), None, None)

    def list_grafana_migrations(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Grafana migrations.

        The last 50 migrations, newest first, with their source and state.

        ``GET /api/observe/migrations`` · requires administrator.
        """
        return self.call("GET", "/api/observe/migrations", query, None)

    def start_migration_from_grafana(self, body: Any) -> Any:
        """Start a migration from Grafana.

        Reads folders, dashboards, data sources (without secrets), library panels, alert rules, contact points, policies and mute timings with a Grafana service account token, through the outbound guard. Needs a recent step-up sign-in.

        ``POST /api/observe/migrations/grafana`` · requires administrator.
        Body schema: ``ObserveMigrationInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/observe/migrations/grafana", None, body)

    def read_migration(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a migration.

        Its state, plan and report.

        ``GET /api/observe/migrations/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/observe/migrations/{id}", {"id": id}), query, None)

    def apply_migration(self, id: str, body: Any) -> Any:
        """Apply a migration.

        Imports the chosen dashboards with data source mapping, maps contact points to Alerters and, with policies, brings mute timings in as time intervals and the notification policy tree in when there is none; lists what was not migrated. Needs a recent step-up sign-in.

        ``POST /api/observe/migrations/{id}/apply`` · requires administrator.
        Body schema: ``ObserveMigrationApply`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/observe/migrations/{id}/apply", {"id": id}), None, body)

    def fetch_dashboard_from_grafana_com(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Fetch a dashboard from grafana.com.

        When grafana.com fetching is on: the dashboard JSON (revision= or the latest), its title and inputs.

        ``GET /api/observe/grafana-com/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/observe/grafana-com/{id}", {"id": id}), query, None)

    def prometheus_compatible_instant_query(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Prometheus-compatible instant query.

        For Grafana and other Prometheus clients during migration; results are cut to the caller's servers.

        ``GET /api/prom/api/v1/query`` · requires any role.
        """
        return self.call("GET", "/api/prom/api/v1/query", query, None)

    def prometheus_compatible_instant_query_form(self) -> Any:
        """Prometheus-compatible instant query (form).

        As the GET form.

        ``POST /api/prom/api/v1/query`` · requires any role.
        """
        return self.call("POST", "/api/prom/api/v1/query", None, None)

    def prometheus_compatible_range_query(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Prometheus-compatible range query.

        start, end and step as Prometheus takes them.

        ``GET /api/prom/api/v1/query_range`` · requires any role.
        """
        return self.call("GET", "/api/prom/api/v1/query_range", query, None)

    def prometheus_compatible_range_query_form(self) -> Any:
        """Prometheus-compatible range query (form).

        As the GET form.

        ``POST /api/prom/api/v1/query_range`` · requires any role.
        """
        return self.call("POST", "/api/prom/api/v1/query_range", None, None)

    def prometheus_compatible_exemplar_query(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Prometheus-compatible exemplar query.

        query, start and end as Prometheus takes them: the exemplars of the query's series selectors, within the caller's environments.

        ``GET /api/prom/api/v1/query_exemplars`` · requires any role.
        """
        return self.call("GET", "/api/prom/api/v1/query_exemplars", query, None)

    def prometheus_compatible_exemplar_query_form(self) -> Any:
        """Prometheus-compatible exemplar query (form).

        As the GET form.

        ``POST /api/prom/api/v1/query_exemplars`` · requires any role.
        """
        return self.call("POST", "/api/prom/api/v1/query_exemplars", None, None)

    def prometheus_compatible_series(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Prometheus-compatible series.

        match[] selectors.

        ``GET /api/prom/api/v1/series`` · requires any role.
        """
        return self.call("GET", "/api/prom/api/v1/series", query, None)

    def prometheus_compatible_series_form(self) -> Any:
        """Prometheus-compatible series (form).

        As the GET form.

        ``POST /api/prom/api/v1/series`` · requires any role.
        """
        return self.call("POST", "/api/prom/api/v1/series", None, None)

    def prometheus_compatible_label_names(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Prometheus-compatible label names.

        Label names of the caller's series.

        ``GET /api/prom/api/v1/labels`` · requires any role.
        """
        return self.call("GET", "/api/prom/api/v1/labels", query, None)

    def prometheus_compatible_label_names_form(self) -> Any:
        """Prometheus-compatible label names (form).

        As the GET form.

        ``POST /api/prom/api/v1/labels`` · requires any role.
        """
        return self.call("POST", "/api/prom/api/v1/labels", None, None)

    def prometheus_compatible_label_values(self, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Prometheus-compatible label values.

        Values of one label in the caller's series.

        ``GET /api/prom/api/v1/label/{name}/values`` · requires any role.
        """
        return self.call("GET", self._path("/api/prom/api/v1/label/{name}/values", {"name": name}), query, None)

    def prometheus_compatible_build_information(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Prometheus-compatible build information.

        For clients that check the server's version.

        ``GET /api/prom/api/v1/status/buildinfo`` · requires any role.
        """
        return self.call("GET", "/api/prom/api/v1/status/buildinfo", query, None)

    def loki_compatible_range_query(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Loki-compatible range query.

        LogQL over WeManageIt's logs, cut to the caller's servers; needs the logs permission.

        ``GET /api/loki/loki/api/v1/query_range`` · requires any role.
        """
        return self.call("GET", "/api/loki/loki/api/v1/query_range", query, None)

    def loki_compatible_instant_query(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Loki-compatible instant query.

        As the range query, at one time.

        ``GET /api/loki/loki/api/v1/query`` · requires any role.
        """
        return self.call("GET", "/api/loki/loki/api/v1/query", query, None)

    def loki_compatible_label_names(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Loki-compatible label names.

        Label names of the caller's log streams.

        ``GET /api/loki/loki/api/v1/labels`` · requires any role.
        """
        return self.call("GET", "/api/loki/loki/api/v1/labels", query, None)

    def loki_compatible_label_values(self, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Loki-compatible label values.

        Values of one label in the caller's log streams.

        ``GET /api/loki/loki/api/v1/label/{name}/values`` · requires any role.
        """
        return self.call("GET", self._path("/api/loki/loki/api/v1/label/{name}/values", {"name": name}), query, None)

    def list_your_web_view_boards(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List your web view boards.

        The caller's own boards, in their order, with their pages. Boards are private: nobody else, administrators included, sees them. blocked on a page says why the current embed policy no longer allows its address; it stays on the board.

        ``GET /api/web-views/boards`` · requires any role.
        """
        return self.call("GET", "/api/web-views/boards", query, None)

    def create_web_view_board(self, body: Any) -> Any:
        """Create a web view board.

        name (up to 60 characters), layout grid or tabs, and up to 48 items. Each item has its own id, an http(s) url without credentials that the embed policy allows, an optional title and icon (a data: URI image of up to 48 KiB), w (2–12 columns, default 6), h (3–20 rows, default 8), sandbox standard or isolated, zoom 50–100 and refresh 0 or 30–86400 seconds. Pages on WeManageIt's own address always run isolated. Up to 50 boards each.

        ``POST /api/web-views/boards`` · requires any role.
        Body schema: ``WebViewBoardInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/web-views/boards", None, body)

    def read_web_view_board(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a web view board.

        Only the board's owner; others receive 404.

        ``GET /api/web-views/boards/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/web-views/boards/{id}", {"id": id}), query, None)

    def update_web_view_board(self, id: str, body: Any) -> Any:
        """Update a web view board.

        Replaces the name, layout and items. Current version required; 409 when the board changed elsewhere. Addresses already on the board are kept even when the embed policy has since tightened; new or changed ones must pass it.

        ``PUT /api/web-views/boards/{id}`` · requires any role.
        Body schema: ``WebViewBoardInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/web-views/boards/{id}", {"id": id}), None, body)

    def delete_web_view_board(self, id: str) -> Any:
        """Delete a web view board.

        Only the board's owner.

        ``DELETE /api/web-views/boards/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/web-views/boards/{id}", {"id": id}), None, None)

    def reorder_your_web_view_boards(self, body: Any) -> Any:
        """Reorder your web view boards.

        ids lists the caller's boards in their new order.

        ``PUT /api/web-views/board-order`` · requires any role.
        Body schema: ``WebViewBoardOrder`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/web-views/board-order", None, body)

    def check_page_for_embedding(self, body: Any) -> Any:
        """Check a page for embedding.

        Core fetches url (following up to 3 redirects) and reports whether it answers, whether its Content-Security-Policy frame-ancestors or X-Frame-Options let origin (the browser's WeManageIt address) frame it, and its title and icon as a data: URI. Core never connects to loopback, link-local or cloud metadata addresses. The browser's network can differ from Core's, so the result is advice. 403 when the embed policy refuses the address; 429 after 30 checks a minute. With checks turned off in the policy, framing is unknown.

        ``POST /api/web-views/probe`` · requires any role.
        Body schema: ``WebViewProbeInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/web-views/probe", None, body)

    def read_embed_policy(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the embed policy.

        anyUrlRole is the lowest role that may embed any address; others may embed the allowedHosts (example.com or *.example.com), the servers' own addresses and WeManageIt's. allowHttp allows plain http:// addresses. probe lets Core check pages.

        ``GET /api/web-views/settings`` · requires any role.
        """
        return self.call("GET", "/api/web-views/settings", query, None)

    def update_embed_policy(self, body: Any) -> Any:
        """Update the embed policy.

        anyUrlRole viewer, operator or admin; up to 100 allowedHosts; allowHttp; probe. Current version required; 409 when it changed. Pages already on boards stay, shown as blocked when the policy no longer allows them.

        ``PUT /api/web-views/settings`` · requires administrator.
        Body schema: ``WebViewSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/web-views/settings", None, body)

    def read_status_overview(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Status overview.

        Monitor counts by status, monitors that are down or pending and certificates expiring within the warning days, uptime over 24 hours across active monitors, maintenance windows on now or within 7 days, and the scheduler's state (checks run, and checks skipped because the previous one was still running).

        ``GET /api/uptime/overview`` · requires any role.
        """
        return self.call("GET", "/api/uptime/overview", query, None)

    def list_monitor_types(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List monitor types.

        Every monitor type this Core can check; agentOnly types run on an agent with -uptime.

        ``GET /api/uptime/types`` · requires any role.
        """
        return self.call("GET", "/api/uptime/types", query, None)

    def list_uptime_monitors(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List uptime monitors.

        Filters: type, parent (a group's ID), tag (a tag ID), state (up, down, pending, maintenance, paused, unknown) and q (name, URL or host). recent=1 adds each monitor's last 40 beats. Secret settings are never returned; secrets names those that are stored. In resource mode, only monitors the caller may read.

        ``GET /api/uptime/monitors`` · requires any role.
        """
        return self.call("GET", "/api/uptime/monitors", query, None)

    def create_uptime_monitor(self, body: Any) -> Any:
        """Create an uptime monitor.

        name (up to 150 characters), type (see /api/uptime/types), spec (the type's settings, with Uptime Kuma's field names), intervalSeconds 20–86400 (push up to 30 days; default 60), retryIntervalSeconds, maxRetries 0–100, resendEvery 0–10000 down checks, parentId (a group), resource (the WeManageIt container, stack, server, Kubernetes workload or Swarm service for those types), proxyId, tags ({id, value}), alerters, certExpiry and domainExpiry. A push monitor's pushToken is returned once.

        ``POST /api/uptime/monitors`` · requires administrator.
        Body schema: ``UptimeMonitorInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/uptime/monitors", None, body)

    def change_several_monitors(self, body: Any) -> Any:
        """Change several monitors.

        action pause or resume (operators) or delete (administrators) for 1–1000 ids, in one transaction.

        ``POST /api/uptime/monitors/bulk`` · requires operator or administrator.
        Body schema: ``UptimeBulk`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/uptime/monitors/bulk", None, body)

    def read_uptime_monitor(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an uptime monitor.

        With its state, uptime over 24 hours, 30 days and a year, and its last 100 beats.

        ``GET /api/uptime/monitors/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/uptime/monitors/{id}", {"id": id}), query, None)

    def update_uptime_monitor(self, id: str, body: Any) -> Any:
        """Update an uptime monitor.

        Replaces the monitor, tags included. Secret settings left out keep their stored value; clearSecrets names those to remove. Current version required; 409 when it changed. Needs write on the monitor.

        ``PUT /api/uptime/monitors/{id}`` · requires administrator.
        Body schema: ``UptimeMonitorInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/uptime/monitors/{id}", {"id": id}), None, body)

    def delete_uptime_monitor(self, id: str) -> Any:
        """Delete an uptime monitor.

        With its history. A deleted group's monitors move to its parent. Needs write on the monitor.

        ``DELETE /api/uptime/monitors/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/monitors/{id}", {"id": id}), None, None)

    def act_on_uptime_monitor(self, id: str, action: str, body: Any) -> Any:
        """Act on an uptime monitor.

        pause, resume, check (now) and status (manual monitors: {status: up, down or maintenance, message}) need execute on the monitor; clone (a paused copy) and push-token (a new push token, returned once) need write.

        ``POST /api/uptime/monitors/{id}/{action}`` · requires operator or administrator.
        Body schema: ``UptimeStatusInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/uptime/monitors/{id}/{action}", {"id": id, "action": action}), None, body)

    def list_monitor_s_beats(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a monitor's beats.

        Newest first over the last hours (1–24, default 1), at most 5000. status 0 down, 1 up, 2 pending, 3 maintenance.

        ``GET /api/uptime/monitors/{id}/beats`` · requires any role.
        """
        return self.call("GET", self._path("/api/uptime/monitors/{id}/beats", {"id": id}), query, None)

    def read_monitor_s_history(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a monitor's history.

        range 1h, 6h, 24h (default), 7d, 30d or 1y: about 300 buckets of up, down and maintenance counts with average, minimum and maximum response times, and the range's uptime. Pending counts as up; maintenance is left out of uptime.

        ``GET /api/uptime/monitors/{id}/stats`` · requires any role.
        """
        return self.call("GET", self._path("/api/uptime/monitors/{id}/stats", {"id": id}), query, None)

    def list_monitor_s_events(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a monitor's events.

        Important beats (status changes), newest first, 100 at a time; before (an RFC 3339 time) pages back.

        ``GET /api/uptime/monitors/{id}/events`` · requires any role.
        """
        return self.call("GET", self._path("/api/uptime/monitors/{id}/events", {"id": id}), query, None)

    def clear_monitor_s_history(self, id: str) -> Any:
        """Clear a monitor's history.

        what=events deletes the events only; what=stats also deletes the uptime statistics; otherwise every beat.

        ``DELETE /api/uptime/monitors/{id}/beats`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/monitors/{id}/beats", {"id": id}), None, None)

    def read_last_saved_response(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the last saved response.

        The start of the last response body, kept when the monitor saves responses (sealed at rest). Needs write on the monitor.

        ``GET /api/uptime/monitors/{id}/response`` · requires administrator.
        """
        return self.call("GET", self._path("/api/uptime/monitors/{id}/response", {"id": id}), query, None)

    def read_monitor_s_vantage_points(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a monitor's vantage points.

        How the monitor is checked now (where: core, agents or core+agents; quorum), each vantage point's latest result (Core, and every agent that checked it in the last 7 days) with whether it is assigned, online and fresh (within 2 × interval + 30 s), and the latest decision: the agreement recorded with the last beat vantage points decided.

        ``GET /api/uptime/monitors/{id}/vantage`` · requires any role.
        """
        return self.call("GET", self._path("/api/uptime/monitors/{id}/vantage", {"id": id}), query, None)

    def read_last_screenshot(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the last screenshot.

        The real-browser monitor's last JPEG screenshot.

        ``GET /api/uptime/monitors/{id}/screenshot`` · requires any role.
        """
        return self.call("GET", self._path("/api/uptime/monitors/{id}/screenshot", {"id": id}), query, None)

    def list_uptime_tags(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List uptime tags.

        With how many monitors carry each.

        ``GET /api/uptime/tags`` · requires any role.
        """
        return self.call("GET", "/api/uptime/tags", query, None)

    def create_uptime_tag(self, body: Any) -> Any:
        """Create an uptime tag.

        name (up to 60 characters, unique) and color (#rrggbb).

        ``POST /api/uptime/tags`` · requires administrator.
        Body schema: ``UptimeTag`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/uptime/tags", None, body)

    def update_uptime_tag(self, id: str, body: Any) -> Any:
        """Update an uptime tag.

        ``PUT /api/uptime/tags/{id}`` · requires administrator.
        Body schema: ``UptimeTag`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/uptime/tags/{id}", {"id": id}), None, body)

    def delete_uptime_tag(self, id: str) -> Any:
        """Delete an uptime tag.

        Removes it from every monitor.

        ``DELETE /api/uptime/tags/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/tags/{id}", {"id": id}), None, None)

    def list_uptime_proxies(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List uptime proxies.

        Passwords are never returned; hasPassword says whether one is stored.

        ``GET /api/uptime/proxies`` · requires any role.
        """
        return self.call("GET", "/api/uptime/proxies", query, None)

    def create_uptime_proxy(self, body: Any) -> Any:
        """Create an uptime proxy.

        protocol http, https, socks4, socks5 or socks5h; host; port; optional username and password (sealed). default makes it the choice for new HTTP monitors; applyToAll sets it on every HTTP, keyword and JSON query monitor.

        ``POST /api/uptime/proxies`` · requires administrator.
        Body schema: ``UptimeProxy`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/uptime/proxies", None, body)

    def update_uptime_proxy(self, id: str, body: Any) -> Any:
        """Update an uptime proxy.

        An empty password keeps the stored one. Current version required; 409 when it changed.

        ``PUT /api/uptime/proxies/{id}`` · requires administrator.
        Body schema: ``UptimeProxy`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/uptime/proxies/{id}", {"id": id}), None, body)

    def delete_uptime_proxy(self, id: str) -> Any:
        """Delete an uptime proxy.

        Monitors using it connect directly.

        ``DELETE /api/uptime/proxies/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/proxies/{id}", {"id": id}), None, None)

    def list_maintenance_windows(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List maintenance windows.

        Each window, whether it is on now, and its current or next occurrence.

        ``GET /api/uptime/maintenance`` · requires any role.
        """
        return self.call("GET", "/api/uptime/maintenance", query, None)

    def create_maintenance_window(self, body: Any) -> Any:
        """Create a maintenance window.

        strategy manual (on while active), single (starts to ends), recurring-interval (every intervalDays from starts), recurring-weekday (weekdays 0–6, Sunday first), recurring-day-of-month (daysOfMonth 1–31, -1 for the last day) or cron (5 fields, lasting durationMinutes). Recurring windows run from startTime to endTime (HH:MM, crossing midnight when the end is earlier) in timezone (IANA), between the optional starts and ends dates. monitorIds are silenced, with a group's monitors: their beats are maintenance and nothing is notified.

        ``POST /api/uptime/maintenance`` · requires operator or administrator.
        Body schema: ``UptimeWindow`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/uptime/maintenance", None, body)

    def update_maintenance_window(self, id: str, body: Any) -> Any:
        """Update a maintenance window.

        Current version required; 409 when it changed.

        ``PUT /api/uptime/maintenance/{id}`` · requires operator or administrator.
        Body schema: ``UptimeWindow`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/uptime/maintenance/{id}", {"id": id}), None, body)

    def delete_maintenance_window(self, id: str) -> Any:
        """Delete a maintenance window.

        ``DELETE /api/uptime/maintenance/{id}`` · requires operator or administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/maintenance/{id}", {"id": id}), None, None)

    def add_alerter_to_every_monitor(self, id: str) -> Any:
        """Add an Alerter to every monitor.

        Uptime Kuma's apply on all existing monitors: the Alerter is added to every monitor that does not have it; monitors returns how many changed.

        ``POST /api/uptime/alerters/{id}/apply`` · requires administrator.
        """
        return self.call("POST", self._path("/api/uptime/alerters/{id}/apply", {"id": id}), None, None)

    def read_uptime_metrics_for_prometheus(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read uptime metrics for Prometheus.

        Prometheus text format with Uptime Kuma's metric names: monitor_status (0 down, 1 up, 2 pending, 3 maintenance), monitor_response_time (ms), monitor_cert_days_remaining and monitor_cert_is_valid, labelled with monitor_id, monitor_name, monitor_type, monitor_url (without credentials, query string or fragment), monitor_hostname and monitor_port. Paused monitors are left out. Scrape with an API key as a bearer token.

        ``GET /api/uptime/metrics`` · requires any role.
        """
        return self.call("GET", "/api/uptime/metrics", query, None)

    def list_status_pages(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List status pages.

        Every page without its groups and files; in resource mode, the pages the caller may read.

        ``GET /api/uptime/pages`` · requires any role.
        """
        return self.call("GET", "/api/uptime/pages", query, None)

    def create_status_page(self, body: Any) -> Any:
        """Create a status page.

        title (up to 150 characters), name (internal, unique; defaults to the title), slug (the address /status/<slug>: 1–64 lower-case letters, digits and dashes, unique), description and footer (Markdown), logo (one of the page's images), theme auto, dark or light, published, options (showTags, showPoweredBy, showCertExpiry, refreshSeconds 0 or 20–86400, noindex, externalImages, incidentDays 1–365, embed, showDetails (show checks' own messages instead of generic words), analytics {provider google, umami, plausible or matomo, id, url, integrity: the script's SRI hash, required for a self-hosted server}), css (sanitized on save; up to 256 KiB) and groups of monitors ({id, name, monitors: [{monitorId, displayName, showUrl}]}).

        ``POST /api/uptime/pages`` · requires administrator.
        Body schema: ``StatusPageInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/uptime/pages", None, body)

    def read_status_page(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a status page.

        With its groups and files.

        ``GET /api/uptime/pages/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/uptime/pages/{id}", {"id": id}), query, None)

    def update_status_page(self, id: str, body: Any) -> Any:
        """Update a status page.

        Replaces the page, groups included. Current version required; 409 when it changed. Needs write on the page.

        ``PUT /api/uptime/pages/{id}`` · requires administrator.
        Body schema: ``StatusPageInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/uptime/pages/{id}", {"id": id}), None, body)

    def delete_status_page(self, id: str) -> Any:
        """Delete a status page.

        With its files. Needs write on the page.

        ``DELETE /api/uptime/pages/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/pages/{id}", {"id": id}), None, None)

    def upload_status_page_file(self, id: str, body: Any) -> Any:
        """Upload a status page file.

        name and data (base64, up to 1 MiB): PNG, JPEG, GIF, WebP, ICO, SVG without scripts or external links, WOFF or WOFF2, recognised by their bytes; up to 50 per page. CSS refers to them as assets/<id>.

        ``POST /api/uptime/pages/{id}/assets`` · requires administrator.
        Body schema: ``StatusPageAssetInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/uptime/pages/{id}/assets", {"id": id}), None, body)

    def delete_status_page_file(self, id: str, asset: str) -> Any:
        """Delete a status page file.

        A logo that was this file is cleared.

        ``DELETE /api/uptime/pages/{id}/assets/{asset}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/pages/{id}/assets/{asset}", {"id": id, "asset": asset}), None, None)

    def list_status_page_s_domains(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a status page's domains.

        The page's custom domains and its base domain name (auto), each with its state (pending until the routing proof and the DNS or TXT ownership proof succeed, verified, or failed when a verified domain stops answering), certificate mode (tls acme, internal or proxy), token, the last check (what the system resolver, 1.1.1.1 and 8.8.8.8 see, whether that points at this Core or Cloudflare's proxy, the routing proof, the optional TXT record and advice in plain words) and, once verified, the certificate's state.

        ``GET /api/uptime/pages/{id}/domains`` · requires any role.
        """
        return self.call("GET", self._path("/api/uptime/pages/{id}/domains", {"id": id}), query, None)

    def add_status_page_domain(self, id: str, body: Any) -> Any:
        """Add a status page domain.

        hostname (a DNS name with at least one dot, IDNA allowed; no wildcards, IP addresses or Core's own names; one page per name), tls (acme, default for public names; internal, default otherwise; or proxy) and sameSite (true to allow a name under Core's own registrable domain, otherwise refused). Up to 100 per page. The page is served on the name once GET http://<hostname>/.well-known/wemanageit-status/<token> reaches this Core and the name is shown to be yours (DNS pointing at the domain targets, or a TXT record _wemanageit-status.<hostname> holding the token): run a check, or wait for the next (every 10 minutes while pending, daily once verified). Needs write on the page.

        ``POST /api/uptime/pages/{id}/domains`` · requires administrator.
        Body schema: ``StatusDomainInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/uptime/pages/{id}/domains", {"id": id}), None, body)

    def change_status_page_domain(self, id: str, domain: str, body: Any) -> Any:
        """Change a status page domain.

        tls acme, internal or proxy. Base domain names take their mode from the Status Settings page. domain is the domain's ID or name.

        ``PUT /api/uptime/pages/{id}/domains/{domain}`` · requires administrator.
        Body schema: ``StatusDomainTLS`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/uptime/pages/{id}/domains/{domain}", {"id": id, "domain": domain}), None, body)

    def remove_status_page_domain(self, id: str, domain: str) -> Any:
        """Remove a status page domain.

        The name stops serving the page at once and its certificate is no longer requested. Base domain names are removed by clearing the base domain or unpublishing the page.

        ``DELETE /api/uptime/pages/{id}/domains/{domain}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/pages/{id}/domains/{domain}", {"id": id, "domain": domain}), None, None)

    def check_status_page_domain(self, id: str, domain: str) -> Any:
        """Check a status page domain.

        Checks DNS, the routing proof and the TXT record now and returns the domain. Only the routing proof verifies a domain.

        ``POST /api/uptime/pages/{id}/domains/{domain}/check`` · requires administrator.
        """
        return self.call("POST", self._path("/api/uptime/pages/{id}/domains/{domain}/check", {"id": id, "domain": domain}), None, None)

    def read_status_page_s_design(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a status page's design.

        published (the live template and CSS with its version, starter theme, author and time; null when the page uses the built-in layout and has no CSS), draft (or null), the starter designs (id, name, description, template, css) and the editor's reference: every slot with its attributes and allowed values, the class names Core's markup carries and the CSS custom properties the base theme reads. Needs write on the page.

        ``GET /api/uptime/pages/{id}/design`` · requires administrator.
        """
        return self.call("GET", self._path("/api/uptime/pages/{id}/design", {"id": id}), query, None)

    def save_status_page_s_design_draft(self, id: str, body: Any) -> Any:
        """Save a status page's design draft.

        template (HTML with wmi-* slots, up to 128 KiB), css (up to 256 KiB) and theme (the starter it began from, or empty; a label only). The template is sanitized on save; the CSS is kept as written until it is clean. Answers the draft and findings ({kind removed-element, removed-attribute, removed-url, css, slot or limit, message, line, column}). 400 with error and findings only when the template cannot be read at all (too large, not UTF-8). Not live until published.

        ``PUT /api/uptime/pages/{id}/design/draft`` · requires administrator.
        Body schema: ``StatusDesignInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/uptime/pages/{id}/design/draft", {"id": id}), None, body)

    def discard_status_page_s_design_draft(self, id: str) -> Any:
        """Discard a status page's design draft.

        The published design stays.

        ``DELETE /api/uptime/pages/{id}/design/draft`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/pages/{id}/design/draft", {"id": id}), None, None)

    def publish_status_page_s_design_draft(self, id: str, body: Any) -> Any:
        """Publish a status page's design draft.

        expectedDraftUpdatedAt is the draft's updatedAt the editor saw; 409 when the draft changed or is gone. The draft becomes a new version and the page's live template and CSS; the draft is cleared and the public page shows it at once. 400 with error and findings when the CSS is not clean. An empty template publishes the built-in layout.

        ``POST /api/uptime/pages/{id}/design/publish`` · requires administrator.
        Body schema: ``StatusDesignPublishInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/uptime/pages/{id}/design/publish", {"id": id}), None, body)

    def list_status_page_s_design_versions(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a status page's design versions.

        Published versions, newest first, up to 100: version, author, createdAt and theme.

        ``GET /api/uptime/pages/{id}/design/versions`` · requires administrator.
        """
        return self.call("GET", self._path("/api/uptime/pages/{id}/design/versions", {"id": id}), query, None)

    def restore_status_page_design_version(self, id: str, version: str) -> Any:
        """Restore a status page design version.

        Loads the version into the draft (replacing any draft) with its findings; it is not live until published.

        ``POST /api/uptime/pages/{id}/design/versions/{version}/restore`` · requires administrator.
        """
        return self.call("POST", self._path("/api/uptime/pages/{id}/design/versions/{version}/restore", {"id": id, "version": version}), None, None)

    def preview_status_page_design(self, id: str, body: Any) -> Any:
        """Preview a status page design.

        html is the full page document as the public page would render it with this template and CSS and the page's live data (files as /status/<slug>/assets/<id>), for an <iframe sandbox srcdoc>; findings as for a draft. Saves nothing. Up to 20 previews per user in 10 seconds (429 beyond).

        ``POST /api/uptime/pages/{id}/design/preview`` · requires administrator.
        Body schema: ``StatusDesignInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/uptime/pages/{id}/design/preview", {"id": id}), None, body)

    def list_incidents(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List incidents.

        Open incidents first, then those resolved within days (default 90), with their updates newest first; page limits them to one status page.

        ``GET /api/uptime/incidents`` · requires any role.
        """
        return self.call("GET", "/api/uptime/incidents", query, None)

    def open_incident(self, body: Any) -> Any:
        """Open an incident.

        title, style (info, warning, danger, primary, light, dark), state (investigating, identified, monitoring, resolved), pinned (default true), pageIds, monitorIds and body, the first update in Markdown.

        ``POST /api/uptime/incidents`` · requires operator or administrator.
        Body schema: ``UptimeIncidentInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/uptime/incidents", None, body)

    def update_incident(self, id: str, body: Any) -> Any:
        """Update an incident.

        Replaces its title, style, state, pinning, pages and monitors; body adds an update (a state change without one records "Marked <state>."). resolved closes it. Current version required.

        ``PUT /api/uptime/incidents/{id}`` · requires operator or administrator.
        Body schema: ``UptimeIncidentInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/uptime/incidents/{id}", {"id": id}), None, body)

    def delete_incident(self, id: str) -> Any:
        """Delete an incident.

        With its updates.

        ``DELETE /api/uptime/incidents/{id}`` · requires operator or administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/incidents/{id}", {"id": id}), None, None)

    def list_docker_socket_hosts(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Docker socket hosts.

        Docker hosts outside WeManageIt, read through a read-only socket proxy, with the last Test connection result. Certificates, keys and CAs are never returned; hasCertificate, hasKey and hasCa say which are stored. plain is true for tcp:// to a public address.

        ``GET /api/uptime/docker-hosts`` · requires administrator.
        """
        return self.call("GET", "/api/uptime/docker-hosts", query, None)

    def add_docker_socket_host(self, body: Any) -> Any:
        """Add a Docker socket host.

        name; url tcp://host:port or https://host:port (no path); for https, an optional client certificate and key (PEM, together) and CA (PEM), sealed. Core only sends GET to /_ping, /version, /info, /containers/json and /containers/{id}/json on these hosts.

        ``POST /api/uptime/docker-hosts`` · requires administrator.
        Body schema: ``UptimeDockerHost`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/uptime/docker-hosts", None, body)

    def update_docker_socket_host(self, id: str, body: Any) -> Any:
        """Update a Docker socket host.

        An empty certificate, key or CA keeps the stored one; clear lists those to remove (certificate, key, ca). Changing the address drops the last test result. Current version required; 409 when it changed.

        ``PUT /api/uptime/docker-hosts/{id}`` · requires administrator.
        Body schema: ``UptimeDockerHost`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/uptime/docker-hosts/{id}", {"id": id}), None, body)

    def delete_docker_socket_host(self, id: str) -> Any:
        """Delete a Docker socket host.

        409 while container monitors read it.

        ``DELETE /api/uptime/docker-hosts/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/docker-hosts/{id}", {"id": id}), None, None)

    def test_docker_socket_host(self, id: str) -> Any:
        """Test a Docker socket host.

        Checks /_ping and /version (API 1.41–1.47; outside is a warning), lists containers, then confirms the proxy refuses GET /secrets, GET /images/json and POST /containers/wmi-probe-does-not-exist/start (a 404 there means the proxy lets writes through), and flags plain tcp:// to a public address. Each step has a state (good, warning, bad or skipped) and a message; the result is stored on the host.

        ``POST /api/uptime/docker-hosts/{id}/test`` · requires administrator.
        """
        return self.call("POST", self._path("/api/uptime/docker-hosts/{id}/test", {"id": id}), None, None)

    def list_docker_socket_host_s_containers(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a Docker socket host's containers.

        Every container, stopped ones included, for the container monitor picker. 502 when the proxy does not answer.

        ``GET /api/uptime/docker-hosts/{id}/containers`` · requires administrator.
        """
        return self.call("GET", self._path("/api/uptime/docker-hosts/{id}/containers", {"id": id}), query, None)

    def read_status_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Status settings.

        ``GET /api/uptime/settings`` · requires any role.
        """
        return self.call("GET", "/api/uptime/settings", query, None)

    def read_vantage_points(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the vantage points.

        Core's network (canaries, Core's checks failing while agents report up in the last minute, degraded mode), every agent that runs uptime checks (-uptime) with its state (fresh, stale, offline or revoked), plan versions, results and the monitors it checks, the watchers, and the defaults for monitors left at the default vantage.

        ``GET /api/uptime/vantage`` · requires any role.
        """
        return self.call("GET", "/api/uptime/vantage", query, None)

    def update_vantage_defaults(self, body: Any) -> Any:
        """Update the vantage defaults.

        Monitors left at the default vantage are checked by any `any` (1–10) of the uptime agents, with tag when set, agreeing by quorum (all, majority or any). Agents' plans are rebuilt. Audited.

        ``PUT /api/uptime/vantage`` · requires administrator.
        Body schema: ``UptimeVantageDefaults`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/uptime/vantage", None, body)

    def list_core_down_watchers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List the Core-down watchers.

        Watchers in priority order with the Alerters they may send through, and the Alerter kinds watchers may use.

        ``GET /api/uptime/watchers`` · requires any role.
        """
        return self.call("GET", "/api/uptime/watchers", query, None)

    def replace_core_down_watchers(self, body: Any) -> Any:
        """Replace the Core-down watchers.

        Up to 3 agents that run uptime checks, in priority order, each with 1–10 enabled Alerters of plain HTTPS kinds (webhook, template webhook, ntfy, Gotify, Slack, Discord, Telegram, Teams, Google Chat, Matrix, Pushover, PagerDuty, Opsgenie). Their destinations are added, sealed, to the watchers' plans. An empty list removes every watcher. Only trusted uptime vantage points can be watchers. Audited.

        ``PUT /api/uptime/watchers`` · requires administrator.
        Body schema: ``UptimeWatchersInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/uptime/watchers", None, body)

    def approve_or_trust_uptime_vantage_point(self, id: str, body: Any) -> Any:
        """Approve or trust an uptime vantage point.

        Agents become vantage points only when approved here (or by their install key): enabled gives the server a check plan and counts its results; trusted also sends it monitors' credentials and lets it be a watcher. Disabling drops its trust and its watcher role. Agents' plans are rebuilt. Audited.

        ``PUT /api/uptime/vantage/agents/{id}`` · requires administrator.
        Body schema: ``UptimeVantageAgentSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/uptime/vantage/agents/{id}", {"id": id}), None, body)

    def dismiss_uptime_vantage_request(self, id: str) -> Any:
        """Dismiss an uptime vantage request.

        Forgets that a server's agent posted uptime results without approval; it is listed again if it posts again. Audited.

        ``DELETE /api/uptime/vantage/requests/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/vantage/requests/{id}", {"id": id}), None, None)

    def update_status_settings(self, body: Any) -> Any:
        """Update Status settings.

        canaries (up to 10: gateway, public, host:port over TCP or an http(s) URL; omitted keeps them) are what Core checks every 30 seconds to tell its own network trouble from services'. retentionDays 1–365 for raw beats (statistics are kept 26 hours by minute, 92 days by hour and 5 years by day); certDays (1–365, up to 10) before a certificate expires to warn; concurrency 8–4096 checks at once (applies when the scheduler restarts); chromium, an absolute path for real-browser checks; baseDomain (every published page is also served at <slug>.<baseDomain>, verified like any domain; empty for none) with baseTls (acme, internal or proxy); domainTargets (up to 10 IP addresses or host names status domains should point at; empty uses the public URL's host). Current version required.

        ``PUT /api/uptime/settings`` · requires administrator.
        Body schema: ``UptimeSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/uptime/settings", None, body)

    def list_uptime_kuma_imports(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Uptime Kuma imports.

        The last 100 reads of Uptime Kuma, newest first; applied counts items created or updated.

        ``GET /api/uptime/imports`` · requires administrator.
        """
        return self.call("GET", "/api/uptime/imports", query, None)

    def read_uptime_kuma(self, body: Any) -> Any:
        """Read Uptime Kuma.

        Reads Kuma once and saves what it found, sealed, with a plan. source backup: file, a Kuma 1.x backup's JSON (or WeManageIt's export). source live: address, username, password and token (the 2FA code) of Kuma 1.x or 2.x, over Socket.IO; Kuma 2.x's SQLite database is read this way. source mariadb: host, port, username, password, database and tls of Kuma 2.x's MariaDB, read-only. historyDays (1–365, live and mariadb) also reads heartbeats. Credentials are not stored. 400 says why Kuma could not be read (wrong password, a 2FA code is needed or was refused, unreachable).

        ``POST /api/uptime/imports`` · requires administrator.
        Body schema: ``UptimeKumaSource`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/uptime/imports", None, body)

    def read_uptime_kuma_import_plan(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an Uptime Kuma import plan.

        Every item (tags, proxies, notifications, monitors, maintenance, status pages, incidents, domains) with its status (new, exists by name, attention with reasons), planned action (create, update or skip), the allowed actions, notes and the last result; Kuma's Docker hosts with their environments. Secrets are never returned.

        ``GET /api/uptime/imports/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/uptime/imports/{id}", {"id": id}), query, None)

    def map_uptime_kuma_import(self, id: str, body: Any) -> Any:
        """Map an Uptime Kuma import.

        dockerHosts maps Kuma Docker host IDs to Docker environment IDs (empty leaves one unmapped; by default names are matched); appriseUrl is the Apprise API address for Kuma's Apprise notifications. Current version required.

        ``PUT /api/uptime/imports/{id}/mapping`` · requires administrator.
        Body schema: ``UptimeImportMapping`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/uptime/imports/{id}/mapping", {"id": id}), None, body)

    def apply_uptime_kuma_import(self, id: str, body: Any) -> Any:
        """Apply an Uptime Kuma import.

        Runs an uptime.import execution that creates or updates items in dependency order through the API as you, and records a result per item: created, updated, skipped, attention (with the reason) or failed. actions maps item keys to create, update or skip (others keep the planned action); history imports the heartbeats read with the import into the checks and statistics of monitors it creates; paused creates monitors paused. Applying again skips what now exists. Current version required.

        ``POST /api/uptime/imports/{id}/apply`` · requires administrator.
        Body schema: ``UptimeImportApply`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/uptime/imports/{id}/apply", {"id": id}), None, body)

    def delete_uptime_kuma_import(self, id: str) -> Any:
        """Delete an Uptime Kuma import.

        Removes what was read, with its secrets; imported items stay.

        ``DELETE /api/uptime/imports/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/uptime/imports/{id}", {"id": id}), None, None)

    def export_monitors_in_uptime_kuma_s_format(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Export monitors in Uptime Kuma's format.

        An Uptime Kuma 1.x backup (Settings → Backup) of WeManageIt's monitors, Alerters as notifications, tags, proxies and Docker hosts. Secrets (passwords, headers, bodies, tokens, webhook addresses) are left out unless secrets=true. Push tokens are never included. Monitor types Kuma lacks are listed under wemanageit.skipped.

        ``GET /api/uptime/export`` · requires administrator.
        """
        return self.call("GET", "/api/uptime/export", query, None)

    def find_server_s_web_interfaces(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Find a server's web interfaces.

        Containers with a web interface: published TCP ports (at the server's address: the saved one, the endpoint's host, or WeManageIt's own host for a local socket; ports bound to loopback are left out, as are well-known database, mail and broker ports, and other ports are marked likely false), Traefik router Host rules, Caddy and Homepage labels, a wemanageit.web.url label and plugins' public Pangolin routes. Each link says whether the embed policy allows it. Published web ports are listed in unaddressed while the address is unknown. Kubernetes clusters are not searched. Needs read access to the server.

        ``GET /api/environments/{id}/web-apps`` · requires any role.
        """
        return self.call("GET", self._path("/api/environments/{id}/web-apps", {"id": id}), query, None)

    def set_server_s_web_address(self, id: str, body: Any) -> Any:
        """Set a server's web address.

        address is the host name or IP address browsers reach the server's published ports at, without a scheme or port; empty clears it. Needs write access to the server.

        ``PUT /api/environments/{id}/web-address`` · requires administrator.
        Body schema: ``WebViewAddress`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/environments/{id}/web-address", {"id": id}), None, body)

    def replace_website_members(self, id: str, body: Any) -> Any:
        """Replace website members.

        members is the full list of userId and role (editor or publisher); username is ignored.

        ``PUT /api/websites/sites/{id}/members`` · requires administrator.
        Body schema: ``WebsiteMembersInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/websites/sites/{id}/members", {"id": id}), None, body)

    def queue_checkout_operation(self, id: str, action: str, body: Any = None) -> Any:
        """Queue a checkout operation.

        pull fetches the repository's branch or pinned commit in Core, sends it to the server and runs the on-clone script the first time or the on-pull script after. run runs command (or the saved command) in the checkout. remove deletes the checkout from the server. On a Builder, each pull or run takes a server, clones afresh (on-clone script), runs the command for run, then removes the directory; remove is refused. Scripts run as the agent's user.

        ``POST /api/checkouts/{id}/{action}`` · requires administrator.
        Body schema: ``CheckoutRun`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/checkouts/{id}/{action}", {"id": id, "action": action}), None, body)

    def list_builders(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Builders.

        Server pools with each server's running work and connection, and AWS Builders with their instances from the last 7 days. The AWS secret access key is never returned; hasSecret says whether one is saved.

        ``GET /api/builders`` · requires administrator.
        """
        return self.call("GET", "/api/builders", query, None)

    def create_builder(self, body: Any) -> Any:
        """Create a Builder.

        kind servers: environmentIds (1–50 Docker servers or engines) and slots (runs per server at once, 1–16); each run takes the least busy online server with a free slot and waits while all are busy. kind aws: aws.region, accessKeyId, secretAccessKey (write-only), imageId (an AMI; Docker is installed on first boot when missing), instanceType, optional subnetId, securityGroupIds, keyName and instanceProfile; spot with optional spotMaxPrice and onDemandFallback; maxInstances (1–50, default 2); coreUrl (https, default the public URL from Settings) and coreCa; agentImage; setup (a root shell script run before the agent, such as docker login); bootMinutes (2–60) and maxMinutes (10–1440, after which an instance shuts itself down). Each run launches one instance with a one-time onboarding key, waits for its agent, and terminates and forgets it afterwards. Audited.

        ``POST /api/builders`` · requires administrator.
        Body schema: ``BuilderInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/builders", None, body)

    def update_builder(self, id: str, body: Any) -> Any:
        """Update a Builder.

        Current version required. An empty secretAccessKey keeps the saved one.

        ``PUT /api/builders/{id}`` · requires administrator.
        Body schema: ``BuilderInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/builders/{id}", {"id": id}), None, body)

    def delete_builder(self, id: str) -> Any:
        """Delete a Builder.

        409 while builds or checkouts use it, or its instances are not yet terminated.

        ``DELETE /api/builders/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/builders/{id}", {"id": id}), None, None)

    def check_builder(self, id: str) -> Any:
        """Check a Builder.

        For AWS, a dry-run launch with the saved settings, which AWS answers without starting anything; for server pools, how many servers can take work.

        ``POST /api/builders/{id}/check`` · requires administrator.
        """
        return self.call("POST", self._path("/api/builders/{id}/check", {"id": id}), None, None)

    def list_image_builds(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List image builds.

        Builds with their source, settings, last commit, images and build number. Secret values are never returned; secretNames lists them.

        ``GET /api/builds`` · requires administrator.
        """
        return self.call("GET", "/api/builds", query, None)

    def create_image_build(self, body: Any) -> Any:
        """Create an image build.

        source git (repositoryId, optional branch and full commit overrides, context and dockerfile in the repository), inline (dockerfileContent) or host (an absolute context on a server running the agent, or on Core with the local socket). builder buildx or docker. Set environmentId, or builderId to build on a Builder (Git or inline sources, with push). tags may use {number}, {commit}, {branch} and {date}. push uses matching registry credentials. Saving does not build.

        ``POST /api/builds`` · requires administrator.
        Body schema: ``ImageBuildInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/builds", None, body)

    def update_image_build(self, id: str, body: Any) -> Any:
        """Update an image build.

        Current version required. An empty secret value keeps the saved one; omit a secret to remove it.

        ``PUT /api/builds/{id}`` · requires administrator.
        Body schema: ``ImageBuildInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/builds/{id}", {"id": id}), None, body)

    def delete_image_build(self, id: str) -> Any:
        """Delete an image build.

        Built images are left alone.

        ``DELETE /api/builds/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/builds/{id}", {"id": id}), None, None)

    def queue_image_build(self, id: str) -> Any:
        """Queue an image build.

        409 while the build is running. Cancel a running build by cancelling its execution. Builds on agent-managed servers need the agent started with -builds.

        ``POST /api/builds/{id}/run`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/builds/{id}/run", {"id": id}), None, None)

    def list_actions(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Actions.

        Scripts are omitted; includes each Action's latest run. workspace filters by workspace ID.

        ``GET /api/actions`` · requires administrator.
        """
        return self.call("GET", "/api/actions", query, None)

    def read_where_scripts_run(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read where scripts run.

        defaultEnvironmentId is the Default Docker Server for Container Runtimes: container runtimes of scripts placed on WeManageIt (settings.placement core) run there when no bundled runner offers them, and any image and the browser always do. runner is the bundled runner (tag wmi-runner): its live workers and the runtimes they offer.

        ``GET /api/actions/placement`` · requires administrator.
        """
        return self.call("GET", "/api/actions/placement", query, None)

    def set_where_scripts_run(self, body: Any) -> Any:
        """Set where scripts run.

        Sets defaultEnvironmentId, a Docker Server or empty for none; runner is read only.

        ``PUT /api/actions/placement`` · requires administrator.
        Body schema: ``ScriptPlacement`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/actions/placement", None, body)

    def read_script_isolation(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read script isolation.

        The sandbox Actions get when they choose none, whether every run must be sandboxed, and process: whether Core can run process sandboxes (available, or why not).

        ``GET /api/actions/isolation`` · requires administrator.
        """
        return self.call("GET", "/api/actions/isolation", query, None)

    def set_script_isolation(self, body: Any) -> Any:
        """Set script isolation.

        default is a sandbox profile: mode process (bubblewrap namespaces around Deno on Core or a native run on a Linux worker, with Deno's permissions) or container (a container with no capabilities, no privilege escalation and the limits below, on a Docker server; Deno Actions then run in denoland/deno); network full, none or allowlist (hosts; Deno only); readPaths and writePaths on the host; memoryMb, cpus, pids; and for containers readOnlyRoot, runtime (such as runsc) and user. An Action's own settings.sandbox replaces the default. required refuses runs without a sandbox. SQL and SSH Actions are never sandboxed. Workers that predate sandboxes refuse sandboxed runs.

        ``PUT /api/actions/isolation`` · requires administrator.
        Body schema: ``ScriptIsolation`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/actions/isolation", None, body)

    def read_actions_runtime(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Actions runtime.

        TypeScript declarations for the authenticated wmi client and the Deno version on Core (empty when unavailable).

        ``GET /api/actions/runtime`` · requires administrator.
        """
        return self.call("GET", "/api/actions/runtime", query, None)

    def read_supported_language_matrix(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the supported-language matrix.

        For each runtime: where it runs, the pinned image or Deno version, whether anything can run it now (Deno on Core, a Docker server, or a live worker with the interpreter), input inference, the package ecosystem, shared modules, durable workflows, live workers reporting the interpreter, and the automated tests behind it. Conditional evidence runs only where the interpreter is configured for the test suite.

        ``GET /api/actions/languages`` · requires administrator.
        """
        return self.call("GET", "/api/actions/languages", query, None)

    def create_action(self, body: Any) -> Any:
        """Create an Action.

        TypeScript run with Deno, or another runtime. Script up to 256 KiB; default arguments up to 16 KiB. workspaceId places it (the default workspace when empty); names are unique per workspace. settings.placement says where a container runtime runs: core (WeManageIt, the default: the bundled runner, else the Default Docker Server for Container Runtimes, or a worker with settings.tag) or container (on the Docker Server in settings.environmentId). host runs a POSIX Shell, Bash, Python, Perl or PowerShell script on Server hosts through their agents (instance administrators with manage access to every target only): settings.host has runAs (default root), timeoutSeconds (default 600, at most 86400) and targets (servers by ID, Server tags, Fleet groups).

        ``POST /api/actions`` · requires administrator.
        Body schema: ``ActionInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/actions", None, body)

    def read_action(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an Action.

        Scripts are encrypted at rest and may contain secrets.

        ``GET /api/actions/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/actions/{id}", {"id": id}), query, None)

    def update_action(self, id: str, body: Any) -> Any:
        """Update an Action.

        Current version required. The runtime cannot change (409); create a copy in another language.

        ``PUT /api/actions/{id}`` · requires administrator.
        Body schema: ``ActionInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/actions/{id}", {"id": id}), None, body)

    def delete_action(self, id: str, body: Any) -> Any:
        """Delete an Action.

        Current version required. Moves it to its workspace's trash; run history remains in Executions.

        ``DELETE /api/actions/{id}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/actions/{id}", {"id": id}), None, body)

    def run_action(self, id: str, body: Any) -> Any:
        """Run an Action.

        Current version required. Supplied arguments override defaults and are checked against the inputs schema (400 lists what is wrong); secret inputs name Shared Configuration values, resolved when the run starts. The script is snapshotted; one run per Action at a time. Cancel with POST /api/jobs/{id}/cancel. An Action placed on Server hosts returns a HostRun instead (header X-WMI-Host-Run): one run on each target Server whose agent offers Host Scripts. It waits (state waiting) for an Approval of kind hostscript naming the script, version, SHA-256, its inputs and every Server, answered by the approver groups in settings.host.approvers or else the workspace's administrators, not by whoever started it unless settings.host.allowStarterApproval; approving fails the run if the deployed version, its inputs as stored or its Servers changed. Run Without Approval (PUT /api/actions/{id}/host-waiver) skips it on the Servers it was confirmed for. A run that might take longer than 72 hours (batches of 64 Servers, each waiting up to 15 minutes for offline agents and running to its timeout) is refused, at save and at start. The run's execution (kind action.host) holds status lines only, never script output, and only instance administrators read, list or cancel it; GET /api/host-runs/{id} has each Server's output.

        ``POST /api/actions/{id}/run`` · requires administrator.
        Body schema: ``ActionRun`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/actions/{id}/run", {"id": id}), None, body)

    def preview_server_host_targets(self, body: Any) -> Any:
        """Preview Server host targets.

        Resolves servers, tags and Fleet groups to the Servers a host script would run on, and those it would skip with the reason (Host Scripts Not Enabled, Not Managed by an Agent, Agent Runs in a Container, Kubernetes Clusters Do Not Run Host Scripts). Instance administrators; lists only Servers the caller may manage, counting the others in hidden.

        ``POST /api/actions/host-targets`` · requires administrator.
        Body schema: ``HostTargets`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/actions/host-targets", None, body)

    def list_host_runs(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List host runs.

        Instance administrators. Latest 50 runs on Server hosts with each Server's status, without output.

        ``GET /api/actions/{id}/host-runs`` · requires administrator.
        """
        return self.call("GET", self._path("/api/actions/{id}/host-runs", {"id": id}), query, None)

    def read_host_run(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a host run.

        Instance administrators. Each Server's status, reason, exit code, duration and the last 1 MiB of its output, with a summary such as 5 Succeeded, 1 Failed, 1 Offline.

        ``GET /api/host-runs/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/host-runs/{id}", {"id": id}), query, None)

    def read_run_without_approval(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Run Without Approval.

        Instance administrators. Whether runs of the deployed version on Server hosts skip their Approval, for which version and script SHA-256, on which Servers (servers), and who turned it on. notCovered lists Servers its targets match now that it was not confirmed for: runs skip them (Not Covered by Run Without Approval) until it is turned on again.

        ``GET /api/actions/{id}/host-waiver`` · requires administrator.
        """
        return self.call("GET", self._path("/api/actions/{id}/host-waiver", {"id": id}), query, None)

    def set_run_without_approval(self, id: str, body: Any) -> Any:
        """Set Run Without Approval.

        Instance administrators, with a recent sign-in to turn it on. Binds to the deployed version (version must be it), its script SHA-256 and the Servers its targets match now that can run it: servers must list exactly their IDs (from POST /api/actions/host-targets), else 409. Turning it on again refreshes them; deploying or saving a new version turns it off. Test runs of drafts and runs from Procedure steps and Flow nodes always wait for an Approval; the change calendar still applies. Audited as action.approval.waived, and again on each run it covers.

        ``PUT /api/actions/{id}/host-waiver`` · requires administrator.
        Body schema: ``HostWaiverInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/actions/{id}/host-waiver", {"id": id}), None, body)

    def cancel_host_run(self, id: str) -> Any:
        """Cancel a host run.

        Instance administrators. Stops the scripts still running and the Servers not yet started.

        ``POST /api/host-runs/{id}/cancel`` · requires administrator.
        """
        return self.call("POST", self._path("/api/host-runs/{id}/cancel", {"id": id}), None, None)

    def list_action_runs(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Action runs.

        Latest 50 runs, with whether each was a test run of the draft, the deployed version it used and whether it has a result; read output through GET /api/jobs/{id}.

        ``GET /api/actions/{id}/runs`` · requires administrator.
        """
        return self.call("GET", self._path("/api/actions/{id}/runs", {"id": id}), query, None)

    def read_action_run_s_result(self, id: str, job: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an Action run's result.

        What the script's main function returned, or wrote to WMI_RESULT, as JSON (up to 1 MiB); SQL returns its last result as {"table-row": [[columns], rows...]}. result is null when there is none.

        ``GET /api/actions/{id}/runs/{job}/result`` · requires administrator.
        """
        return self.call("GET", self._path("/api/actions/{id}/runs/{job}/result", {"id": id, "job": job}), query, None)

    def read_action_s_inputs_from_its_script(self, body: Any) -> Any:
        """Read an Action's inputs from its script.

        Reads main's parameters (TypeScript, Python, PHP, Ruby), a PowerShell param() block, Nushell def main, Bash and POSIX Shell "${1:-default}" variables or SQL -- $1 name (type) = default comments, and merges them into schema, keeping titles, descriptions, formats, pickers, defaults and required set by hand.

        ``POST /api/actions/infer`` · requires administrator.
        Body schema: ``ActionInfer`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/actions/infer", None, body)

    def read_windmill_scripts_for_importing(self, body: Any) -> Any:
        """Read Windmill scripts for importing.

        files are the contents of a wmill sync pull folder (paths relative to it) or single scripts. Each script's code is paired with its .script.yaml, its language mapped to a runtime and its schema to inputs; warnings list what to change, such as Windmill client calls. Nothing is saved: create each script with POST /api/actions. Flows, resources, variables and other files are listed as skipped with the reason.

        ``POST /api/actions/import/windmill`` · requires administrator.
        Body schema: ``ActionWindmillImportInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/actions/import/windmill", None, body)

    def save_draft(self, id: str, body: Any) -> Any:
        """Save the draft.

        The shared draft; runs keep using the deployed version. version is the deployed version the draft starts from.

        ``PUT /api/actions/{id}/draft`` · requires administrator.
        Body schema: ``ActionInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/actions/{id}/draft", {"id": id}), None, body)

    def discard_draft(self, id: str) -> Any:
        """Discard the draft.

        ``DELETE /api/actions/{id}/draft`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/actions/{id}/draft", {"id": id}), None, None)

    def deploy_draft(self, id: str, body: Any) -> Any:
        """Deploy the draft.

        Makes the draft the next version with a message and keeps it in the history. 409 when the deployed version is not version or not the one the draft started from.

        ``POST /api/actions/{id}/deploy`` · requires administrator.
        Body schema: ``ActionDeploy`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/actions/{id}/deploy", {"id": id}), None, body)

    def test_draft(self, id: str, body: Any) -> Any:
        """Test the draft.

        Runs the draft (or the deployed version when there is no draft) as a test run, with arguments checked against its inputs.

        ``POST /api/actions/{id}/test`` · requires administrator.
        Body schema: ``ActionRun`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/actions/{id}/test", {"id": id}), None, body)

    def list_deployed_versions(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List deployed versions.

        Newest first, with messages; scripts are omitted.

        ``GET /api/actions/{id}/versions`` · requires administrator.
        """
        return self.call("GET", self._path("/api/actions/{id}/versions", {"id": id}), query, None)

    def read_deployed_version(self, id: str, version: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a deployed version.

        With its script, arguments and inputs, for comparison.

        ``GET /api/actions/{id}/versions/{version}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/actions/{id}/versions/{version}", {"id": id, "version": version}), query, None)

    def run_action_and_wait_for_its_result(self, id: str, body: Any) -> Any:
        """Run an Action and wait for its result.

        Runs the deployed version and waits up to timeoutSeconds (default 60, at most 300). 200 with the result and output when it finished; 202 with the job while it still runs. For a durable workflow it waits for the whole run and returns workflowRunId.

        ``POST /api/actions/{id}/call`` · requires administrator.
        Body schema: ``ActionCall`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/actions/{id}/call", {"id": id}), None, body)

    def list_apps(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List apps.

        Full-code apps, without their files; workspace filters.

        ``GET /api/apps`` · requires administrator.
        """
        return self.call("GET", "/api/apps", query, None)

    def create_app(self, body: Any) -> Any:
        """Create an app.

        framework react, svelte or vanilla; path is where it is served (/apps/<path>), unique. Without files, it starts from the framework's template.

        ``POST /api/apps`` · requires administrator.
        Body schema: ``AppInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/apps", None, body)

    def list_resource_types(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List resource types.

        Workspace members. The built-in types and the workspace's own (workspaceId; the default workspace when absent). Fields with the password format are secret.

        ``GET /api/resource-types`` · requires any role.
        """
        return self.call("GET", "/api/resource-types", query, None)

    def create_resource_type(self, body: Any) -> Any:
        """Create a resource type.

        Workspace developers and admins. The schema is a JSON Schema object, the subset Action inputs use.

        ``POST /api/resource-types`` · requires any role.
        Body schema: ``ResourceTypeInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/resource-types", None, body)

    def update_resource_type(self, id: str, body: Any) -> Any:
        """Update a resource type.

        Workspace developers and admins. Current version required.

        ``PUT /api/resource-types/{id}`` · requires any role.
        Body schema: ``ResourceTypeInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/resource-types/{id}", {"id": id}), None, body)

    def delete_resource_type(self, id: str) -> Any:
        """Delete a resource type.

        Workspace developers and admins; only types no resource uses.

        ``DELETE /api/resource-types/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/resource-types/{id}", {"id": id}), None, None)

    def list_connection_resources(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List connection resources.

        The resources of a workspace (workspaceId) the caller may read, optionally of one type. Secret fields are named in secrets; their values are never returned.

        ``GET /api/connection-resources`` · requires any role.
        """
        return self.call("GET", "/api/connection-resources", query, None)

    def create_connection_resource(self, body: Any) -> Any:
        """Create a connection resource.

        Workspace developers and admins. Values are checked against the type; secret fields are sealed with the workspace key. $res:name refers to another resource; $var:NAME to Shared Configuration, for administrators only.

        ``POST /api/connection-resources`` · requires any role.
        Body schema: ``ConnectionResourceInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/connection-resources", None, body)

    def resolve_connection_resource(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Resolve a connection resource.

        For running Actions, with their run token only (wmi.getResource): the resource's fields with secrets decrypted and references followed, as the run's user, who needs use access. The values are hidden in the run's output.

        ``GET /api/connection-resources/value`` · requires any role.
        """
        return self.call("GET", "/api/connection-resources/value", query, None)

    def read_connection_resource(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a connection resource.

        Members who may read it. Secret values are never returned.

        ``GET /api/connection-resources/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/connection-resources/{id}", {"id": id}), query, None)

    def update_connection_resource(self, id: str, body: Any) -> Any:
        """Update a connection resource.

        Members who may edit it. Secret fields left out keep their value; clear empties them. Current version required.

        ``PUT /api/connection-resources/{id}`` · requires any role.
        Body schema: ``ConnectionResourceInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/connection-resources/{id}", {"id": id}), None, body)

    def delete_connection_resource(self, id: str) -> Any:
        """Delete a connection resource.

        Members who may edit it. Moves it to the workspace's trash.

        ``DELETE /api/connection-resources/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/connection-resources/{id}", {"id": id}), None, None)

    def list_credentials(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List credentials.

        The Credentials (connection resources of the credential types api_key, header_auth, basic_auth, bearer_token and oauth2) of a workspace (workspaceId) the caller may read, optionally of some types (types, comma-separated), with their status and use count, and the OAuth2 redirect URL to register with providers. Secret values and tokens are never returned.

        ``GET /api/credentials`` · requires any role.
        """
        return self.call("GET", "/api/credentials", query, None)

    def read_credential(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a credential.

        Members who may read it. Secret values and tokens are never returned.

        ``GET /api/credentials/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/credentials/{id}", {"id": id}), query, None)

    def start_o_auth_2_sign_in(self, id: str) -> Any:
        """Start an OAuth2 sign-in.

        Members who may edit an OAuth2 Authorization Code credential. Returns the provider's consent URL, with a single-use state (10 minutes) bound to the caller and, by a SameSite=Lax cookie, to their browser; the provider returns to /oauth/callback, where Core exchanges the code (with PKCE) and seals the tokens.

        ``POST /api/credentials/{id}/oauth/start`` · requires any role.
        """
        return self.call("POST", self._path("/api/credentials/{id}/oauth/start", {"id": id}), None, None)

    def disconnect_o_auth_2_credential(self, id: str) -> Any:
        """Disconnect an OAuth2 credential.

        Members who may edit it. Forgets the stored tokens; the credential stays.

        ``POST /api/credentials/{id}/oauth/disconnect`` · requires any role.
        """
        return self.call("POST", self._path("/api/credentials/{id}/oauth/disconnect", {"id": id}), None, None)

    def list_pipelines(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List pipelines.

        Pipelines of a workspace (workspaceId) the caller may read.

        ``GET /api/pipelines`` · requires any role.
        """
        return self.call("GET", "/api/pipelines", query, None)

    def create_pipeline(self, body: Any) -> Any:
        """Create a pipeline.

        Workspace developers and admins. folderId is the folder whose SQL Actions are the models; automatic runs act as whoever saved the pipeline last.

        ``POST /api/pipelines`` · requires any role.
        Body schema: ``PipelineInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/pipelines", None, body)

    def read_pipeline(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a pipeline.

        Members who may read it. Its models in dependency order (annotations, reads, upstream, column lineage, freshness, latest rows and columns, built partitions), sources, scripts that are not valid models, and recent runs.

        ``GET /api/pipelines/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/pipelines/{id}", {"id": id}), query, None)

    def update_pipeline(self, id: str, body: Any) -> Any:
        """Update a pipeline.

        Members who may edit it. Current version required.

        ``PUT /api/pipelines/{id}`` · requires any role.
        Body schema: ``PipelineInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/pipelines/{id}", {"id": id}), None, body)

    def delete_pipeline(self, id: str) -> Any:
        """Delete a pipeline.

        Members who may edit it. Moves it to the trash; its tables stay.

        ``DELETE /api/pipelines/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/pipelines/{id}", {"id": id}), None, None)

    def run_pipeline(self, id: str, body: Any) -> Any:
        """Run a pipeline.

        Members who may run it. Every model, or models (with downstream, their dependents too); partitions for partitioned models (YYYY-MM-DD, YYYY-MM or key values).

        ``POST /api/pipelines/{id}/run`` · requires any role.
        Body schema: ``PipelineRunInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/pipelines/{id}/run", {"id": id}), None, body)

    def backfill_pipeline(self, id: str, body: Any) -> Any:
        """Backfill a pipeline.

        Members who may run it. Rebuilds a day- or month-partitioned model's partitions from from to to (at most 366) and its downstream models.

        ``POST /api/pipelines/{id}/backfill`` · requires any role.
        Body schema: ``PipelineBackfill`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/pipelines/{id}/backfill", {"id": id}), None, body)

    def read_pipeline_run(self, id: str, run: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a pipeline run.

        Members who may read it. Each model's (and partition's) state, rows, tests, columns and error.

        ``GET /api/pipelines/{id}/runs/{run}`` · requires any role.
        """
        return self.call("GET", self._path("/api/pipelines/{id}/runs/{run}", {"id": id, "run": run}), query, None)

    def list_table_versions(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List table versions.

        Members who may read it. The last five versions of each table model (model filters), with rows and columns.

        ``GET /api/pipelines/{id}/snapshots`` · requires any role.
        """
        return self.call("GET", self._path("/api/pipelines/{id}/snapshots", {"id": id}), query, None)

    def query_table_version(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Query a table version.

        Members who may read it. Rows of model at version (limit, at most 1000), read-only.

        ``GET /api/pipelines/{id}/snapshots/rows`` · requires any role.
        """
        return self.call("GET", self._path("/api/pipelines/{id}/snapshots/rows", {"id": id}), query, None)

    def roll_table_back(self, id: str, body: Any) -> Any:
        """Roll a table back.

        Members who may edit it. Publishes an earlier version's rows as the model's table, as a new version.

        ``POST /api/pipelines/{id}/rollback`` · requires any role.
        Body schema: ``PipelineRollback`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/pipelines/{id}/rollback", {"id": id}), None, body)

    def query_measures(self, id: str, body: Any) -> Any:
        """Query measures.

        Members who may read it. Measures by dimensions from the pipeline's semantic layer, over one model, read-only.

        ``POST /api/pipelines/{id}/metrics`` · requires any role.
        Body schema: ``PipelineMetrics`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/pipelines/{id}/metrics", {"id": id}), None, body)

    def read_workspace_s_data_tables(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the workspace's data tables.

        Members. The PostgreSQL resource the workspace's data tables live in, its search path, who chose it, and error when it cannot be used now.

        ``GET /api/workspaces/{id}/datatables`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/datatables", {"id": id}), query, None)

    def choose_data_tables_database(self, id: str, body: Any) -> Any:
        """Choose the data tables database.

        Workspace admins, who must be able to use the PostgreSQL resource: queries use it as them, checked each time. searchPath lists the schemas unqualified names resolve in.

        ``PUT /api/workspaces/{id}/datatables`` · requires any role.
        Body schema: ``DataTablesInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/workspaces/{id}/datatables", {"id": id}), None, body)

    def stop_using_data_tables(self, id: str) -> Any:
        """Stop using data tables.

        Workspace admins. The database is not changed.

        ``DELETE /api/workspaces/{id}/datatables`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/workspaces/{id}/datatables", {"id": id}), None, None)

    def query_data_tables(self, id: str, body: Any) -> Any:
        """Query the data tables.

        Developers, workspace admins, and runs (wmi.datatable) of operators and above. One statement with $1… parameters, 30-second timeout, at most 1000 rows; readOnly runs it in a read-only transaction. reads and writes name the tables the SQL text refers to, which are recorded.

        ``POST /api/workspaces/{id}/datatables/query`` · requires any role.
        Body schema: ``DataTablesQuery`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/datatables/query", {"id": id}), None, body)

    def list_data_table_schemas(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List data table schemas.

        Developers and workspace admins. Schemas in the search path and those the database user owns, with tables, views, columns, primary keys and row estimates.

        ``GET /api/workspaces/{id}/datatables/schema`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/datatables/schema", {"id": id}), query, None)

    def browse_table(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Browse a table.

        Developers and workspace admins. Read-only; schema and table, optional where/equals, order, descending, limit (100, at most 1000) and offset.

        ``GET /api/workspaces/{id}/datatables/rows`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/datatables/rows", {"id": id}), query, None)

    def insert_row(self, id: str, body: Any) -> Any:
        """Insert a row.

        Developers and workspace admins. Returns the row as stored.

        ``POST /api/workspaces/{id}/datatables/rows`` · requires any role.
        Body schema: ``DataTablesRow`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/datatables/rows", {"id": id}), None, body)

    def update_row(self, id: str, body: Any) -> Any:
        """Update a row.

        Developers and workspace admins. key must match exactly one row (409 otherwise, and nothing changes).

        ``PUT /api/workspaces/{id}/datatables/rows`` · requires any role.
        Body schema: ``DataTablesRow`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/workspaces/{id}/datatables/rows", {"id": id}), None, body)

    def delete_row(self, id: str, body: Any) -> Any:
        """Delete a row.

        Developers and workspace admins. key must match exactly one row.

        ``DELETE /api/workspaces/{id}/datatables/rows`` · requires any role.
        Body schema: ``DataTablesRow`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/workspaces/{id}/datatables/rows", {"id": id}), None, body)

    def change_data_tables_schema(self, id: str, body: Any) -> Any:
        """Change the data tables' schema.

        Developers and workspace admins. Creates schemas and tables, adds, renames and drops columns, renames and drops tables, from checked names and offered types; preview returns the statement without running it.

        ``POST /api/workspaces/{id}/datatables/change`` · requires any role.
        Body schema: ``DataTablesChange`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/datatables/change", {"id": id}), None, body)

    def read_tables_history(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the tables' history.

        Members. How often each table was read and written through WeManageIt, and by which run or person last.

        ``GET /api/workspaces/{id}/datatables/assets`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/datatables/assets", {"id": id}), query, None)

    def read_workspace_s_object_storage(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the workspace's object storage.

        Members. The connection resource (s3, azure_blob or gcs) the workspace stores files in, its prefix, who chose it, and error when it cannot be used now.

        ``GET /api/workspaces/{id}/storage`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/storage", {"id": id}), query, None)

    def choose_workspace_s_object_storage(self, id: str, body: Any) -> Any:
        """Choose the workspace's object storage.

        Workspace admins, who must be able to use the resource: storage reads and writes run as them, checked each time. prefix places the workspace's files in the bucket.

        ``PUT /api/workspaces/{id}/storage`` · requires any role.
        Body schema: ``WorkspaceStorageInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/workspaces/{id}/storage", {"id": id}), None, body)

    def stop_using_object_storage(self, id: str) -> Any:
        """Stop using object storage.

        Workspace admins. Files stay in the bucket.

        ``DELETE /api/workspaces/{id}/storage`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/workspaces/{id}/storage", {"id": id}), None, None)

    def list_stored_files(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List stored files.

        Members. Files under prefix in key order (page continues a listing), with the run and person that last wrote each and how often it was read.

        ``GET /api/workspaces/{id}/storage/objects`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/storage/objects", {"id": id}), query, None)

    def upload_file(self, id: str) -> Any:
        """Upload a file.

        Operators, developers, workspace admins and runs. The body is the file (at most 512 MiB) with its Content-Type. Returns the file reference {s3: key} that runs, flows and apps pass on.

        ``PUT /api/workspaces/{id}/storage/file`` · requires any role.
        """
        return self.call("PUT", self._path("/api/workspaces/{id}/storage/file", {"id": id}), None, None)

    def delete_stored_file(self, id: str) -> Any:
        """Delete a stored file.

        Developers and workspace admins.

        ``DELETE /api/workspaces/{id}/storage/file`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/workspaces/{id}/storage/file", {"id": id}), None, None)

    def list_secret_backends(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List secret backends.

        Administrators acting as themselves. HashiCorp Vault (KV version 2), Azure Key Vault and AWS Secrets Manager backends; credentials are never returned (hasSecret).

        ``GET /api/secret-backends`` · requires administrator.
        """
        return self.call("GET", "/api/secret-backends", query, None)

    def create_secret_backend(self, body: Any) -> Any:
        """Create a secret backend.

        Administrators acting as themselves. secret is the Vault token (or AppRole secret ID with config.roleId), the Azure client secret, or the AWS secret access key; it is sealed. workspaces lists the workspaces whose resources may refer to the backend ($secret:<name>/<key>).

        ``POST /api/secret-backends`` · requires administrator.
        Body schema: ``SecretBackendInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/secret-backends", None, body)

    def update_secret_backend(self, id: str, body: Any) -> Any:
        """Update a secret backend.

        Administrators acting as themselves. An empty secret keeps the stored credentials. Current version required.

        ``PUT /api/secret-backends/{id}`` · requires administrator.
        Body schema: ``SecretBackendInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/secret-backends/{id}", {"id": id}), None, body)

    def delete_secret_backend(self, id: str) -> Any:
        """Delete a secret backend.

        Administrators acting as themselves. Resources that refer to it fail at their next run.

        ``DELETE /api/secret-backends/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/secret-backends/{id}", {"id": id}), None, None)

    def test_secret_backend(self, id: str, body: Any) -> Any:
        """Test a secret backend.

        Administrators acting as themselves. Reads one key and says whether that worked, never with the value.

        ``POST /api/secret-backends/{id}/test`` · requires administrator.
        Body schema: ``SecretBackendTest`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/secret-backends/{id}/test", {"id": id}), None, body)

    def get_default_open_bao_backend(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Get the default OpenBao backend.

        Which backend bao://<mount>/<path>#<key> references read: the backend marked as default, else the OpenBao add-on's, else the only OpenBao or Vault backend. available is false, with a message, when there is none or the workspace (workspaceId, required unless an administrator acting as themselves asks) may not use it; prefix is the workspace's path prefix. Never credentials.

        ``GET /api/secret-references/backend`` · requires any role.
        """
        return self.call("GET", "/api/secret-references/backend", query, None)

    def browse_open_bao_secrets(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Browse OpenBao secrets.

        Names under path (<mount>[/<path>], default secret, or the workspace's prefix): folders and secrets, never values. Administrators acting as themselves browse everything; workspace admins and developers (workspaceId) browse what the default backend serves their workspace, within its prefix.

        ``GET /api/secret-references/browse`` · requires any role.
        """
        return self.call("GET", "/api/secret-references/browse", query, None)

    def list_secret_s_keys(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a secret's keys.

        The key names of the secret at path (<mount>/<path>), with its version and when it was written. Core reads the secret and answers with names only. Same access as browse.

        ``GET /api/secret-references/keys`` · requires any role.
        """
        return self.call("GET", "/api/secret-references/keys", query, None)

    def test_bao_reference(self, body: Any) -> Any:
        """Test a bao:// reference.

        Resolves the reference as a run of workspaceId would (workspace list and path prefix included) and says whether that worked, with the secret's version and when it was written: never the value or its length. Audited as secret.reference.test.

        ``POST /api/secret-references/test`` · requires any role.
        Body schema: ``SecretReferenceTest`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/secret-references/test", None, body)

    def create_open_bao_secret(self, body: Any) -> Any:
        """Create an OpenBao secret.

        Writes a new KV version 2 secret at path (<mount>/<path>) in the default backend with data's keys (1–32, values up to 64 KiB) and returns its reference (key value when given, else the first key). Never overwrites: 409 when a secret exists there. Values never reach WeManageIt's storage or audit trail. Same access as browse.

        ``POST /api/secret-references`` · requires any role.
        Body schema: ``SecretReferenceCreate`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/secret-references", None, body)

    def get_open_bao_installation_s_state(self, installation: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Get an OpenBao installation's state.

        Reads seal status from the installation (5 seconds at most): state is unreachable, uninitialized, sealed or unsealed. coreHoldsKeys is set once Core initialised it; backend is the managed secret backend; snapshot is the container source a backup policy uses for raft snapshots.

        ``GET /api/addons/openbao/installations/{installation}/status`` · requires administrator.
        """
        return self.call("GET", self._path("/api/addons/openbao/installations/{installation}/status", {"installation": installation}), query, None)

    def initialise_open_bao_installation(self, installation: str) -> Any:
        """Initialise an OpenBao installation.

        Once: creates 5 unseal key shares (threshold 3), keeps them sealed with Core's master key and unseals, enables KV version 2 at secret/, AppRole and a stdout audit device, creates Core's AppRole (policy wmi-core) and the snapshot token (policy wmi-snapshot), registers the managed secret backend (default unless another is), then revokes the root token. recoveryKit, the 5 shares, is shown only in this answer; warning is set when a step after initialisation failed. 400 when it is already initialised or unreachable; 409 while another Initialise runs.

        ``POST /api/addons/openbao/installations/{installation}/init`` · requires administrator.
        """
        return self.call("POST", self._path("/api/addons/openbao/installations/{installation}/init", {"installation": installation}), None, None)

    def unseal_open_bao(self, installation: str, body: Any) -> Any:
        """Unseal OpenBao.

        Without a share, Unseal Now: Core unseals it with the keys it holds. With one, for when those cannot: sends the share to OpenBao, never stores it, and answers with the new state and progress.

        ``POST /api/addons/openbao/installations/{installation}/unseal`` · requires administrator.
        Body schema: ``OpenBaoShare`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/addons/openbao/installations/{installation}/unseal", {"installation": installation}), None, body)

    def read_workspace_key_s_status(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the workspace key's status.

        Members. The fingerprint, when it was created and last rotated, and how many sealed values it protects; never the key.

        ``GET /api/workspaces/{id}/encryption-key`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/encryption-key", {"id": id}), query, None)

    def rotate_workspace_key(self, id: str, body: Any) -> Any:
        """Rotate the workspace key.

        Workspace admins (by their own role). Generates a new key, re-encrypts every sealed value of the workspace's resources and trash in one transaction, and discards the old key. key (64 hexadecimal characters) imports a key instead, for administrators only. fingerprint, when given, must be the current key's (409 otherwise).

        ``POST /api/workspaces/{id}/encryption-key`` · requires any role.
        Body schema: ``WorkspaceKeyRotate`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/encryption-key", {"id": id}), None, body)

    def test_connection_resource(self, id: str) -> Any:
        """Test a connection resource.

        Members who may use it. Connects (PostgreSQL, MySQL, SQL Server, S3, HTTP) and says whether it worked, never with the resource's values.

        ``POST /api/connection-resources/{id}/test`` · requires any role.
        """
        return self.call("POST", self._path("/api/connection-resources/{id}/test", {"id": id}), None, None)

    def read_app_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read app settings.

        ``GET /api/apps/settings`` · requires administrator.
        """
        return self.call("GET", "/api/apps/settings", query, None)

    def save_app_settings(self, body: Any) -> Any:
        """Save app settings.

        anonymous lets apps with access anonymous be used without signing in.

        ``PUT /api/apps/settings`` · requires administrator.
        Body schema: ``AppSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/apps/settings", None, body)

    def read_app_templates(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read app templates.

        The starting files of each framework.

        ``GET /api/apps/templates`` · requires administrator.
        """
        return self.call("GET", "/api/apps/templates", query, None)

    def generate_app_s_types(self, body: Any) -> Any:
        """Generate an app's types.

        wmi.d.ts for source files and table names: the wmi module's backend functions, typed from each backend's main, and its tables.

        ``POST /api/apps/types`` · requires administrator.
        Body schema: ``AppTypesInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/apps/types", None, body)

    def read_app(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an app.

        With its files, backends (and their inputs) and deployed build.

        ``GET /api/apps/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/apps/{id}", {"id": id}), query, None)

    def update_app(self, id: str, body: Any) -> Any:
        """Update an app.

        Current version required. Without files, the files stay. access members, anonymous or guests (members, and guest accounts from settings.guestProviders, 1-10 provider IDs, optionally only those in settings.guestGroups; runAs must be publisher); runAs publisher (whoever deployed it) or viewer (administrators only); tables are what the app may select, insert, update and delete, through connections in shared secrets.

        ``PUT /api/apps/{id}`` · requires administrator.
        Body schema: ``AppInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/apps/{id}", {"id": id}), None, body)

    def delete_app(self, id: str, body: Any) -> Any:
        """Delete an app.

        Current version required. Moves it to its workspace's trash.

        ``DELETE /api/apps/{id}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/apps/{id}", {"id": id}), None, body)

    def deploy_app(self, id: str, body: Any) -> Any:
        """Deploy an app.

        Builds the saved version (installing its npm packages, compiling Svelte, bundling with esbuild and snapshotting its backends); once it succeeds, /apps/<path> serves it and its backends run as you. The build ID is in X-WMI-Build.

        ``POST /api/apps/{id}/deploy`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/apps/{id}/deploy", {"id": id}), None, body)

    def preview_app(self, id: str, body: Any) -> Any:
        """Preview an app.

        Builds the given files (or the saved ones) without deploying; administrators open /apps/<path>?preview=<build>. The build ID is in X-WMI-Build.

        ``POST /api/apps/{id}/preview`` · requires administrator.
        Body schema: ``AppPreview`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/apps/{id}/preview", {"id": id}), None, body)

    def list_app_s_builds(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List an app's builds.

        The latest 30, deployed and previews.

        ``GET /api/apps/{id}/builds`` · requires administrator.
        """
        return self.call("GET", self._path("/api/apps/{id}/builds", {"id": id}), query, None)

    def run_backend_from_source(self, id: str, name: str, body: Any) -> Any:
        """Run a backend from source.

        Runs a backend's local source as you, for wmi apps dev. 400 for bad inputs, 500 with error when it fails.

        ``POST /api/apps/{id}/backends/{name}/test`` · requires administrator.
        Body schema: ``AppBackendTest`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/apps/{id}/backends/{name}/test", {"id": id, "name": name}), None, body)

    def list_approvals(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List approvals.

        Approvals in your workspaces that durable workflows and Flows wait for, newest first: waiting ones, or all recent ones with state=all. workspace and run (a workflow run, or a Flow run's first execution) filter. canRespond and why say whether you may answer.

        ``GET /api/approvals`` · requires any role.
        """
        return self.call("GET", "/api/approvals", query, None)

    def read_approval(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an approval.

        With its links: the approval page, and the resume and cancel endpoints (POST /hooks/approvals/{kind}/{run}/{key}/resume or /cancel with the token, a JSON body as the response).

        ``GET /api/approvals/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/approvals/{id}", {"id": id}), query, None)

    def approve(self, id: str, body: Any) -> Any:
        """Approve.

        payload is checked against the approval's form and passed to the run. 403 when you may not respond (not a member, the run's starter when self-approval is off, or outside its groups); 409 when already answered or expired.

        ``POST /api/approvals/{id}/approve`` · requires any role.
        Body schema: ``ApproveInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/approvals/{id}/approve", {"id": id}), None, body)

    def reject(self, id: str, body: Any) -> Any:
        """Reject.

        The waiting call or step fails with the message; a workflow can catch it.

        ``POST /api/approvals/{id}/reject`` · requires any role.
        Body schema: ``RejectInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/approvals/{id}/reject", {"id": id}), None, body)

    def list_groups(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List groups.

        Members and administrators.

        ``GET /api/workspaces/{id}/groups`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/groups", {"id": id}), query, None)

    def create_group(self, id: str, body: Any) -> Any:
        """Create a group.

        Workspace administrators and administrators. members are member user IDs. Approvals can be limited to a group's members.

        ``POST /api/workspaces/{id}/groups`` · requires any role.
        Body schema: ``WorkspaceGroupInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/groups", {"id": id}), None, body)

    def update_group(self, id: str, group: str, body: Any) -> Any:
        """Update a group.

        Current version required.

        ``PUT /api/workspaces/{id}/groups/{group}`` · requires any role.
        Body schema: ``WorkspaceGroupInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/workspaces/{id}/groups/{group}", {"id": id, "group": group}), None, body)

    def delete_group(self, id: str, group: str, body: Any) -> Any:
        """Delete a group.

        Current version required.

        ``DELETE /api/workspaces/{id}/groups/{group}`` · requires any role.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/workspaces/{id}/groups/{group}", {"id": id, "group": group}), None, body)

    def cancel_flow_run(self, job: str) -> Any:
        """Cancel a flow run.

        A run waiting for an approval stops waiting; a running one's current execution is cancelled. 409 when it already ended.

        ``POST /api/flow-runs/{job}/cancel`` · requires administrator.
        """
        return self.call("POST", self._path("/api/flow-runs/{job}/cancel", {"job": job}), None, None)

    def read_schedule_timeline(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the schedule timeline.

        Past occurrences and upcoming ones together, in time order, for hours before and after now (24 by default, at most 168). workspace filters. Workspace members see the Schedules they may read.

        ``GET /api/schedules/timeline`` · requires administrator.
        """
        return self.call("GET", "/api/schedules/timeline", query, None)

    def list_h_t_t_p_routes(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List HTTP routes.

        Routes answer under /r on Core's address. workspace filters. Workspace members see their workspaces' routes.

        ``GET /api/http-routes`` · requires administrator.
        """
        return self.call("GET", "/api/http-routes", query, None)

    def create_h_t_t_p_route(self, body: Any) -> Any:
        """Create an HTTP route.

        kind run (an Action or Flow, mode async, sync or stream) or static (files). auth none, token (a webhook token scoped to the route or *), signature (HMAC-SHA256 of the body in X-WMI-Signature or X-Hub-Signature-256) or user. Paths take :parameters; a method and path belong to one route. Runs go as the route's owner. Workspace Developers and admins route the Flows and Actions they can edit; static routes are for administrators.

        ``POST /api/http-routes`` · requires administrator.
        Body schema: ``HTTPRouteInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/http-routes", None, body)

    def read_h_t_t_p_route(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an HTTP route.

        ``GET /api/http-routes/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/http-routes/{id}", {"id": id}), query, None)

    def update_h_t_t_p_route(self, id: str, body: Any) -> Any:
        """Update an HTTP route.

        Current version required; saving makes you its owner. Workspace Developers and admins change their workspace's run routes.

        ``PUT /api/http-routes/{id}`` · requires administrator.
        Body schema: ``HTTPRouteInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/http-routes/{id}", {"id": id}), None, body)

    def delete_h_t_t_p_route(self, id: str, body: Any) -> Any:
        """Delete an HTTP route.

        Current version required.

        ``DELETE /api/http-routes/{id}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/http-routes/{id}", {"id": id}), None, body)

    def rotate_route_s_signing_secret(self, id: str) -> Any:
        """Rotate a route's signing secret.

        Returned once.

        ``POST /api/http-routes/{id}/secret`` · requires administrator.
        """
        return self.call("POST", self._path("/api/http-routes/{id}/secret", {"id": id}), None, None)

    def list_static_route_s_files(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a static route's files.

        ``GET /api/http-routes/{id}/files`` · requires administrator.
        """
        return self.call("GET", self._path("/api/http-routes/{id}/files", {"id": id}), query, None)

    def replace_static_route_s_files(self, id: str, body: Any) -> Any:
        """Replace a static route's files.

        Up to 500 files and 10 MiB, base64 encoded. A folder serves its index.html; files are served sandboxed.

        ``PUT /api/http-routes/{id}/files`` · requires administrator.
        Body schema: ``RouteFileUpload`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/http-routes/{id}/files", {"id": id}), None, body)

    def list_webhook_tokens(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List webhook tokens.

        workspace filters. Token values are never returned.

        ``GET /api/webhook-tokens`` · requires administrator.
        """
        return self.call("GET", "/api/webhook-tokens", query, None)

    def create_webhook_token(self, body: Any) -> Any:
        """Create a webhook token.

        scopes are route:<id>, action:<id>, flow:<id> or * (every route and endpoint of the workspace). The token is returned once. Send it as Authorization: Bearer or ?token=. Action and Flow endpoints (POST /hooks/actions/{id}, /hooks/flows/{id}, and /wait for the result) run as the token's creator.

        ``POST /api/webhook-tokens`` · requires administrator.
        Body schema: ``WebhookTokenInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/webhook-tokens", None, body)

    def revoke_webhook_token(self, id: str) -> Any:
        """Revoke a webhook token.

        ``DELETE /api/webhook-tokens/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/webhook-tokens/{id}", {"id": id}), None, None)

    def list_workflow_runs(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List workflow runs.

        Runs of a durable workflow Action (one whose script imports ./workflow.ts or wmi_workflow), newest first. Starting one (run, test or call) answers with its first replay's job and the run's ID in the X-WMI-Workflow-Run header.

        ``GET /api/actions/{id}/workflow-runs`` · requires administrator.
        """
        return self.call("GET", self._path("/api/actions/{id}/workflow-runs", {"id": id}), query, None)

    def read_workflow_run(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a workflow run.

        Its state (replaying, waiting, succeeded, failed or cancelled), result or error, and every call in order: tasks, Actions, Flows, sleeps and steps, with their execution, result or error. Calls with the same replay ran in parallel.

        ``GET /api/workflow-runs/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/workflow-runs/{id}", {"id": id}), query, None)

    def cancel_workflow_run(self, id: str) -> Any:
        """Cancel a workflow run.

        Cancels its replay and running calls; it does not resume. 409 when it already ended.

        ``POST /api/workflow-runs/{id}/cancel`` · requires administrator.
        """
        return self.call("POST", self._path("/api/workflow-runs/{id}/cancel", {"id": id}), None, None)

    def read_action_s_dependencies(self, body: Any) -> Any:
        """Read an Action's dependencies.

        What a script needs installed: its requirements block, or the workspace's default set plus the packages its imports name; the shared modules it imports; and the lock, when resolved. resolve queues resolving (jobId) when there is no lock; refresh replaces the lock to pick up newer versions. Container runtimes resolve on settings.environmentId, Deno on Core.

        ``POST /api/action-dependencies`` · requires administrator.
        Body schema: ``ActionDependencyInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/action-dependencies", None, body)

    def read_dependency_lock(self, key: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a dependency lock.

        The lockfiles and pinned packages for a manifest key. 404 until resolved.

        ``GET /api/action-dependencies/locks/{key}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/action-dependencies/locks/{key}", {"key": key}), query, None)

    def read_dependency_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read dependency settings.

        Private registries by ecosystem, the cache retention and the S3 cache bucket. Credentials are Shared Configuration secret names.

        ``GET /api/action-dependencies/settings`` · requires administrator.
        """
        return self.call("GET", "/api/action-dependencies/settings", query, None)

    def update_dependency_settings(self, body: Any) -> Any:
        """Update dependency settings.

        Registry URLs carry no credentials; credential names a shared secret holding user:password or a token. npm registries need a scope unless exclusive; Cargo and RubyGems registries replace the public one.

        ``PUT /api/action-dependencies/settings`` · requires administrator.
        Body schema: ``ActionDependencySettingsInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/action-dependencies/settings", None, body)

    def list_dependency_sets(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List dependency sets.

        A workspace's shared requirement lists (?workspace=, the default workspace otherwise).

        ``GET /api/action-dependency-sets`` · requires administrator.
        """
        return self.call("GET", "/api/action-dependency-sets", query, None)

    def create_dependency_set(self, body: Any) -> Any:
        """Create a dependency set.

        content holds one requirement per line in the ecosystem's syntax. A default set applies to every Action of its ecosystem in the workspace without a requirements block; others are named with @name lines. 409 for a duplicate name or a second default.

        ``POST /api/action-dependency-sets`` · requires administrator.
        Body schema: ``ActionDependencySetInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/action-dependency-sets", None, body)

    def update_dependency_set(self, id: str, body: Any) -> Any:
        """Update a dependency set.

        ``PUT /api/action-dependency-sets/{id}`` · requires administrator.
        Body schema: ``ActionDependencySetInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/action-dependency-sets/{id}", {"id": id}), None, body)

    def delete_dependency_set(self, id: str) -> Any:
        """Delete a dependency set.

        ``DELETE /api/action-dependency-sets/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/action-dependency-sets/{id}", {"id": id}), None, None)

    def list_dependency_caches(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List dependency caches.

        Cache volumes with installed packages, by server; fromS3 marks ones copied from the S3 cache.

        ``GET /api/action-dependencies/caches`` · requires administrator.
        """
        return self.call("GET", "/api/action-dependencies/caches", query, None)

    def remove_dependency_cache(self, environment: str, key: str) -> Any:
        """Remove a dependency cache.

        Removes the volume from the server; the next run installs again. 409 while a container uses it.

        ``DELETE /api/action-dependencies/caches/{environment}/{key}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/action-dependencies/caches/{environment}/{key}", {"environment": environment, "key": key}), None, None)

    def upload_codebase(self, body: Any) -> Any:
        """Upload a codebase.

        The request body is a .tar.gz of files and directories (no links), up to 50 MiB, unpacking to at most 200 MiB and 10,000 files. Set codebase on an Action or draft to the returned hash; runs unpack it next to the script. Unused uploads are removed after a day.

        ``POST /api/action-codebases`` · requires administrator.
        Body schema: ``CodebaseArchive`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/action-codebases", None, body)

    def read_codebase(self, hash: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a codebase.

        Its size, top-level names and first 500 files.

        ``GET /api/action-codebases/{hash}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/action-codebases/{hash}", {"hash": hash}), query, None)

    def list_terminals(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List terminals.

        Open and recently ended sessions from every administrator. Sessions live in Core's memory: they survive browser disconnects but end when Core restarts.

        ``GET /api/terminals`` · requires administrator.
        """
        return self.call("GET", "/api/terminals", query, None)

    def open_terminal(self, body: Any) -> Any:
        """Open a terminal.

        target server opens a host shell on an agent-managed server started with -terminal; target container opens an exec session on any engine. Omit shell for the default. login (target server, step-ca add-on) opens an SSH Login instead: Core logs in to the server's sshd through its agent as that Unix login with a 5-minute certificate, when an SSH Login rule allows it (403 asking for a recent sign-in when the rule does). via teleport (target server, a Teleport connection with Terminals on whose node is matched to the Server) opens it through Teleport's proxy as login instead: as user (default) impersonates the signed-in person's Teleport user, as wemanageit uses Core's own Teleport identity and its service logins. Servers that deny host shells or Teleport terminals refuse them (403); a Server set to Require SSH Login refuses every Server terminal but SSH Logins (403). At most 32 open terminals, 8 per environment.

        ``POST /api/terminals`` · requires administrator.
        Body schema: ``TerminalInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/terminals", None, body)

    def list_teleport_connections(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Teleport connections.

        Connected Teleport clusters, disconnected ones included, with state (connected, unreachable, identity-expiring, checking or disconnected), the cluster and version, the identity's user and expiry, checks (per Use For switch, empty when the identity's role allows it), node counts, answers not yet applied in Teleport and the newest audit event read. Never the identity file.

        ``GET /api/teleport/connections`` · requires administrator.
        """
        return self.call("GET", "/api/teleport/connections", query, None)

    def connect_teleport_cluster(self, body: Any) -> Any:
        """Connect a Teleport cluster.

        proxyAddress is the web proxy (host:port). identityMode tbot reads identityPath (tbot's identity output, read again as tbot renews it); file stores the uploaded identity (sealed, never shown again). Core connects first: a Use For switch is refused (409) while Core cannot reach the cluster or the identity's role does not allow it. Needs a recent sign-in (step-up). Audited (teleport.connection.create, without the identity).

        ``POST /api/teleport/connections`` · requires administrator.
        Body schema: ``TeleportConnectionInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/teleport/connections", None, body)

    def read_teleport_connection(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Teleport connection.

        As in the list.

        ``GET /api/teleport/connections/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/teleport/connections/{id}", {"id": id}), query, None)

    def change_teleport_connection(self, id: str, body: Any) -> Any:
        """Change a Teleport connection.

        As creating; an empty identity keeps the stored one. Needs a recent sign-in (step-up). Audited (teleport.connection.update).

        ``PUT /api/teleport/connections/{id}`` · requires administrator.
        Body schema: ``TeleportConnectionInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/teleport/connections/{id}", {"id": id}), None, body)

    def disconnect_or_reconnect_teleport_connection(self, id: str, action: str) -> Any:
        """Disconnect or reconnect a Teleport connection.

        action disconnect stops all syncing and Teleport Terminals through it; its nodes, mappings, sessions and history are kept. reconnect starts again. Needs a recent sign-in (step-up). Audited.

        ``POST /api/teleport/connections/{id}/{action}`` · requires administrator.
        """
        return self.call("POST", self._path("/api/teleport/connections/{id}/{action}", {"id": id, "action": action}), None, None)

    def list_teleport_cluster_s_nodes(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a Teleport cluster's nodes.

        Each node with the Server it is matched to and how: label (wemanageit/server = the Server's ID or name), hostname, address, manual, ambiguous (candidates Servers fit) or none. goneAt is set for nodes no longer listed.

        ``GET /api/teleport/connections/{id}/nodes`` · requires administrator.
        """
        return self.call("GET", self._path("/api/teleport/connections/{id}/nodes", {"id": id}), query, None)

    def map_teleport_node_to_server(self, id: str, node: str, body: Any) -> Any:
        """Map a Teleport node to a Server.

        A manual mapping, kept over automatic matching; an empty serverId keeps the node matched to no Server. Audited (teleport.node.map).

        ``PUT /api/teleport/connections/{id}/nodes/{node}`` · requires administrator.
        Body schema: ``TeleportNodeMapping`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/teleport/connections/{id}/nodes/{node}", {"id": id, "node": node}), None, body)

    def match_teleport_node_automatically_again(self, id: str, node: str) -> Any:
        """Match a Teleport node automatically again.

        Drops the manual mapping; the next sync matches the node again. Audited (teleport.node.unmap).

        ``DELETE /api/teleport/connections/{id}/nodes/{node}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/teleport/connections/{id}/nodes/{node}", {"id": id, "node": node}), None, None)

    def list_approval_rules_for_teleport_access_requests(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List approval rules for Teleport access requests.

        In order: the first rule whose match (a glob over the requested roles and resources, such as prod-* or node/db-*) fits names the groups that approve.

        ``GET /api/teleport/connections/{id}/rules`` · requires administrator.
        """
        return self.call("GET", self._path("/api/teleport/connections/{id}/rules", {"id": id}), query, None)

    def replace_approval_rules_for_teleport_access_requests(self, id: str, body: Any) -> Any:
        """Replace approval rules for Teleport access requests.

        Groups must exist in the connection's approval workspace. Requests no rule fits are approved by the connection's default approvers, or administrators. Needs a recent sign-in (step-up). Audited (teleport.rules.update).

        ``PUT /api/teleport/connections/{id}/rules`` · requires administrator.
        Body schema: ``TeleportRules`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/teleport/connections/{id}/rules", {"id": id}), None, body)

    def read_teleport_setup_snippets(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Teleport setup snippets.

        The wemanageit role, the bot command, a tbot configuration and how to run tbot next to Core (Compose, systemd, Helm). proxy fills in the proxy address.

        ``GET /api/teleport/setup`` · requires administrator.
        """
        return self.call("GET", "/api/teleport/setup", query, None)

    def read_teleport_access_request_s_approval_status(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Teleport access request's Approval status.

        For an Approval of kind teleport you can see: the request's state in Teleport, and whether the answer given in WeManageIt is applied (applyState pending while Teleport cannot be reached, then applied, failed or conflict), with a link to the request in Teleport.

        ``GET /api/teleport/approvals/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/teleport/approvals/{id}", {"id": id}), query, None)

    def read_server_s_teleport_access(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Server's Teleport access.

        The Teleport nodes matched to the Server, its 20 latest Teleport sessions with links to their recordings in Teleport, and the connections a Teleport Terminal can open through.

        ``GET /api/servers/{id}/teleport`` · requires administrator.
        """
        return self.call("GET", self._path("/api/servers/{id}/teleport", {"id": id}), query, None)

    def list_logins_teleport_allows_you_on_server(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List the logins Teleport allows you on a Server.

        Core asks Teleport for a 5-minute certificate for you (as user, the default, by impersonation) or for its own identity (as wemanageit, limited to the connection's service logins) and lists the logins in it. 409 with the reason when Teleport is unreachable, you have no Teleport user, or Teleport refuses.

        ``GET /api/servers/{id}/teleport/logins`` · requires administrator.
        """
        return self.call("GET", self._path("/api/servers/{id}/teleport/logins", {"id": id}), query, None)

    def read_terminal_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read terminal settings.

        ``GET /api/terminals/settings`` · requires administrator.
        """
        return self.call("GET", "/api/terminals/settings", query, None)

    def save_terminal_settings(self, body: Any) -> Any:
        """Save terminal settings.

        Disabling server or container terminals also closes the open ones. idleMinutes 5–10080 applies to sessions nobody is attached to.

        ``PUT /api/terminals/settings`` · requires administrator.
        Body schema: ``TerminalSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/terminals/settings", None, body)

    def read_terminal(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a terminal.

        ``GET /api/terminals/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/terminals/{id}", {"id": id}), query, None)

    def close_terminal(self, id: str) -> Any:
        """Close a terminal.

        Hangs up the shell and disconnects attached viewers.

        ``DELETE /api/terminals/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/terminals/{id}", {"id": id}), None, None)

    def run_command_in_terminal(self, id: str, body: Any) -> Any:
        """Run a command in a terminal.

        Runs one command line in the session's shell (POSIX sh syntax) and returns its output and exit status, waiting up to timeoutSeconds (1–600, default 60). On timeout the command keeps running. One command at a time per terminal.

        ``POST /api/terminals/{id}/execute`` · requires administrator.
        Body schema: ``TerminalCommand`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/terminals/{id}/execute", {"id": id}), None, body)

    def list_environment_groups(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List environment groups.

        Administrators see every group; others see the groups they were granted access to, without variables or access lists. members are the environments the group holds now: those chosen explicitly plus those whose tags match (any or all of matchTags). Edge groups only hold agent-managed servers. role is the caller's: admin, operator or viewer.

        ``GET /api/fleets/groups`` · requires any role.
        """
        return self.call("GET", "/api/fleets/groups", query, None)

    def create_environment_group(self, body: Any) -> Any:
        """Create an environment group.

        kind environment or edge; purpose stage, customer, site, business-unit or other. environmentIds and matchTags (matchMode any or all) choose the members. variables are per-group configuration, stored encrypted, substituted into fleet deployments for the group's environments. Tags remain separate from groups.

        ``POST /api/fleets/groups`` · requires administrator.
        Body schema: ``FleetGroupInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/fleets/groups", None, body)

    def update_environment_group(self, id: str, body: Any) -> Any:
        """Update an environment group.

        Current version required; 409 when the group changed.

        ``PUT /api/fleets/groups/{id}`` · requires administrator.
        Body schema: ``FleetGroupInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/fleets/groups/{id}", {"id": id}), None, body)

    def delete_environment_group(self, id: str) -> Any:
        """Delete an environment group.

        409 while a fleet deployment, policy or Edge job targets it. Environments are unaffected.

        ``DELETE /api/fleets/groups/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/fleets/groups/{id}", {"id": id}), None, None)

    def set_group_wide_access(self, id: str, body: Any) -> Any:
        """Set group-wide access.

        Replaces who may use every environment in the group: viewer sees its fleet deployments and Edge jobs, operator also deploys them, runs Edge jobs and deploys catalog applications to the group. Platform viewers never operate, whatever the grant.

        ``PUT /api/fleets/groups/{id}/access`` · requires administrator.
        Body schema: ``FleetAccessInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/fleets/groups/{id}/access", {"id": id}), None, body)

    def preview_group_members(self, body: Any) -> Any:
        """Preview group members.

        The environments a draft group would hold. Changes nothing.

        ``POST /api/fleets/preview`` · requires administrator.
        Body schema: ``FleetGroupInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/fleets/preview", None, body)

    def read_device_variables(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read device variables.

        An environment's own variables, layered over its groups' in fleet deployments.

        ``GET /api/fleets/devices/{id}/variables`` · requires administrator.
        """
        return self.call("GET", self._path("/api/fleets/devices/{id}/variables", {"id": id}), query, None)

    def set_device_variables(self, id: str, body: Any) -> Any:
        """Set device variables.

        Replaces the environment's variables (up to 200), stored encrypted.

        ``PUT /api/fleets/devices/{id}/variables`` · requires administrator.
        Body schema: ``FleetVariables`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/fleets/devices/{id}/variables", {"id": id}), None, body)

    def list_fleet_deployments(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List fleet deployments.

        Administrators see every deployment; others see those on environments they can access, without the definition or variables. targets are the environments deployed to, with their last execution's state.

        ``GET /api/fleets/deployments`` · requires any role.
        """
        return self.call("GET", "/api/fleets/deployments", query, None)

    def create_fleet_deployment(self, body: Any) -> Any:
        """Create a fleet deployment.

        One Compose project on every Docker environment of groupIds plus environmentIds. source inline (compose) or git (repositoryId and file; configDir holds groups/<group>.env and devices/<environment>.env). Variables layer: the deployment's, WMI_ENVIRONMENT, WMI_ENVIRONMENT_ID, WMI_DEPLOYMENT and WMI_GROUPS, each targeted group's variables then its Git file, then the environment's device variables then its Git file. autoReconcile redeploys when the branch moves or a target drifts. Saving does not deploy.

        ``POST /api/fleets/deployments`` · requires administrator.
        Body schema: ``FleetDeployment`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/fleets/deployments", None, body)

    def update_fleet_deployment(self, id: str, body: Any) -> Any:
        """Update a fleet deployment.

        Current version required.

        ``PUT /api/fleets/deployments/{id}`` · requires administrator.
        Body schema: ``FleetDeployment`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/fleets/deployments/{id}", {"id": id}), None, body)

    def delete_fleet_deployment(self, id: str) -> Any:
        """Delete a fleet deployment.

        Forgets the deployment. Saved stacks and running services on its environments are left as they are.

        ``DELETE /api/fleets/deployments/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/fleets/deployments/{id}", {"id": id}), None, None)

    def plan_fleet_deployment(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Plan a fleet deployment.

        Administrators, or operators of every targeted environment. Renders the definition for each environment and compares it with the saved stack: create, update (with a diff), unchanged or blocked (a Kubernetes cluster, another fleet deployment of the same project, a substitution error or an enforced governance policy). missing lists variables left for Compose. Changes nothing.

        ``GET /api/fleets/deployments/{id}/plan`` · requires any role.
        """
        return self.call("GET", self._path("/api/fleets/deployments/{id}/plan", {"id": id}), query, None)

    def deploy_fleet_deployment(self, id: str, body: Any) -> Any:
        """Deploy a fleet deployment.

        Administrators, or operators of every targeted environment. Saves each environment's rendered definition as its Compose stack and queues a deploy there, one execution per environment. environmentIds limits it to some targets; redeploy includes unchanged ones; commit pins a Git commit. Blocked targets are skipped with their reason.

        ``POST /api/fleets/deployments/{id}/deploy`` · requires any role.
        Body schema: ``FleetDeployInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/fleets/deployments/{id}/deploy", {"id": id}), None, body)

    def list_governance_policies(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List governance policies.

        Each with its last report: findings per environment, fleet deployment drift and problems.

        ``GET /api/fleets/policies`` · requires administrator.
        """
        return self.call("GET", "/api/fleets/policies", query, None)

    def create_governance_policy(self, body: Any) -> Any:
        """Create a governance policy.

        Rules for every environment in groupIds: registries (allowed hosts, digests, no latest), docker setup (privileged, host namespaces, bind mounts outside allowed paths, devices, capabilities, sysctls, restart policy, memory limit, labels), kubernetes setup (namespaces, privileged, host namespaces, hostPath, resource limits, non-root, service types, labels) and selfService guardrails for the application catalog. enforce blocks Compose deployments, container pulls and catalog deployments that break it; otherwise it only reports. autoRemediate redeploys drifted fleet deployment targets when checked. Several policies combine, the strictest winning.

        ``POST /api/fleets/policies`` · requires administrator.
        Body schema: ``FleetPolicy`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/fleets/policies", None, body)

    def update_governance_policy(self, id: str, body: Any) -> Any:
        """Update a governance policy.

        Current version required. Clears the last report.

        ``PUT /api/fleets/policies/{id}`` · requires administrator.
        Body schema: ``FleetPolicy`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/fleets/policies/{id}", {"id": id}), None, body)

    def delete_governance_policy(self, id: str) -> Any:
        """Delete a governance policy.

        Nothing deployed changes.

        ``DELETE /api/fleets/policies/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/fleets/policies/{id}", {"id": id}), None, None)

    def check_governance_policy(self, id: str) -> Any:
        """Check a governance policy.

        Checks the saved stacks of the groups' Docker environments and the workloads and Services of their Kubernetes clusters (outside kube-* namespaces) against the rules, and compares fleet deployments with what is saved on their targets: changed, missing or pending. Policies are also checked every 5 minutes.

        ``POST /api/fleets/policies/{id}/check`` · requires administrator.
        """
        return self.call("POST", self._path("/api/fleets/policies/{id}/check", {"id": id}), None, None)

    def remediate_drift(self, id: str) -> Any:
        """Remediate drift.

        Deploys the expected definitions again on the groups' environments that drifted from their fleet deployments. Rule findings need a change to the definition and are not remediated.

        ``POST /api/fleets/policies/{id}/remediate`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/fleets/policies/{id}/remediate", {"id": id}), None, None)

    def test_policy_rules(self, body: Any) -> Any:
        """Test policy rules.

        Checks a Compose file (kind compose) or Kubernetes manifest (kind kubernetes) against draft rules. Changes nothing.

        ``POST /api/fleets/policies/test`` · requires administrator.
        Body schema: ``FleetRulesTest`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/fleets/policies/test", None, body)

    def list_edge_jobs(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Edge jobs.

        Administrators see every job; others the jobs on servers they can access. lastRun is the latest run with each server's execution state.

        ``GET /api/fleets/edge-jobs`` · requires any role.
        """
        return self.call("GET", "/api/fleets/edge-jobs", query, None)

    def create_edge_job(self, body: Any) -> Any:
        """Create an Edge job.

        A shell script (up to 64 KiB) run with sh -c on every Docker server of groupIds plus environmentIds, in a short-lived container of image (default alpine:3.22). hostAccess runs it privileged with the host's PID and network namespaces, chrooted into the host's root filesystem. schedule is an optional five-field cron expression in timezone; enabled pauses it. timeoutSeconds 10–86400.

        ``POST /api/fleets/edge-jobs`` · requires administrator.
        Body schema: ``FleetEdgeJob`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/fleets/edge-jobs", None, body)

    def update_edge_job(self, id: str, body: Any) -> Any:
        """Update an Edge job.

        Current version required. Saving recalculates the next run.

        ``PUT /api/fleets/edge-jobs/{id}`` · requires administrator.
        Body schema: ``FleetEdgeJob`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/fleets/edge-jobs/{id}", {"id": id}), None, body)

    def delete_edge_job(self, id: str) -> Any:
        """Delete an Edge job.

        Deletes its run history; executions already queued continue.

        ``DELETE /api/fleets/edge-jobs/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/fleets/edge-jobs/{id}", {"id": id}), None, None)

    def run_edge_job(self, id: str) -> Any:
        """Run an Edge job.

        Administrators, or operators of every targeted server. Queues one execution per server; asynchronous agents run it at their next check-in. A server still running the job from an earlier run, or a Kubernetes cluster, is recorded as skipped with the reason.

        ``POST /api/fleets/edge-jobs/{id}/run`` · requires any role.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/fleets/edge-jobs/{id}/run", {"id": id}), None, None)

    def list_edge_job_runs(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Edge job runs.

        The 50 latest runs, newest first, each with its servers' execution states; output is in Executions.

        ``GET /api/fleets/edge-jobs/{id}/runs`` · requires any role.
        """
        return self.call("GET", self._path("/api/fleets/edge-jobs/{id}/runs", {"id": id}), query, None)

    def cancel_edge_job_run(self, id: str) -> Any:
        """Cancel an Edge job run.

        Cancels the run's executions that have not finished.

        ``POST /api/fleets/edge-runs/{id}/cancel`` · requires any role.
        """
        return self.call("POST", self._path("/api/fleets/edge-runs/{id}/cancel", {"id": id}), None, None)

    def list_application_templates(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List application templates.

        Built-in templates (IDs builtin:<name>, read-only), community templates imported from template lists, and custom templates, by title. kind compose or kubernetes. Parameters have a type (text, number, boolean, select or password), a default, options and preset: a predefined value people deploying cannot change or see.

        ``GET /api/templates`` · requires administrator.
        """
        return self.call("GET", "/api/templates", query, None)

    def create_application_template(self, body: Any) -> Any:
        """Create an application template.

        name is a unique slug that no built-in template uses. The definition is a Compose file or Kubernetes manifest; ${PARAMETER} references are substituted inside YAML values after parsing, so a value never changes the file's structure, and references to other names stay for Compose. The definition must render and parse with the defaults.

        ``POST /api/templates`` · requires administrator.
        Body schema: ``AppTemplate`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/templates", None, body)

    def update_application_template(self, id: str, body: Any) -> Any:
        """Update an application template.

        Current version required. Built-in templates cannot be changed.

        ``PUT /api/templates/{id}`` · requires administrator.
        Body schema: ``AppTemplate`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/templates/{id}", {"id": id}), None, body)

    def delete_application_template(self, id: str) -> Any:
        """Delete an application template.

        Deployments made from it are unaffected. Built-in templates cannot be deleted.

        ``DELETE /api/templates/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/templates/{id}", {"id": id}), None, None)

    def preview_rendered_template(self, id: str, body: Any) -> Any:
        """Preview a rendered template.

        Renders the definition with the values over the defaults. Changes nothing.

        ``POST /api/templates/{id}/preview`` · requires administrator.
        Body schema: ``AppTemplateValues`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/templates/{id}/preview", {"id": id}), None, body)

    def import_community_templates(self, body: Any) -> Any:
        """Import community templates.

        Reads a Portainer-format template list (versions 2 and 3) from an https url or pasted json. Container templates become Compose templates named community-<title>, with their environment variables as parameters; importing again replaces them. Stack templates that read their Compose file from Git are skipped with the reason.

        ``POST /api/templates/import`` · requires administrator.
        Body schema: ``AppTemplateImport`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/templates/import", None, body)

    def list_catalogs(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List catalogs.

        Administrators see every catalog with its templates and predefined values; others see published catalogs, with the templates' definitions and predefined values hidden.

        ``GET /api/templates/catalogs`` · requires any role.
        """
        return self.call("GET", "/api/templates/catalogs", query, None)

    def create_catalog(self, body: Any) -> Any:
        """Create a catalog.

        entries are templates with presets: predefined parameter values people deploying cannot change or see. groupIds limits where the catalog deploys (empty: any environment the person operates through a group). Published catalogs are visible to everyone; self-service deployments from them run as the administrator who last saved the catalog.

        ``POST /api/templates/catalogs`` · requires administrator.
        Body schema: ``AppCatalog`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/templates/catalogs", None, body)

    def update_catalog(self, id: str, body: Any) -> Any:
        """Update a catalog.

        Current version required.

        ``PUT /api/templates/catalogs/{id}`` · requires administrator.
        Body schema: ``AppCatalog`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/templates/catalogs/{id}", {"id": id}), None, body)

    def delete_catalog(self, id: str) -> Any:
        """Delete a catalog.

        Deployments made from it are kept.

        ``DELETE /api/templates/catalogs/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/templates/catalogs/{id}", {"id": id}), None, None)

    def deploy_application(self, body: Any) -> Any:
        """Deploy an application.

        Administrators deploy any template anywhere. Operators deploy from a published catalog (catalogId) to environments they operate through group access, within the catalog's groups and the guardrails of the environment's policies: disabled, allowed catalogs, a name prefix, a per-person limit and approval (the deployment is then pending until an administrator approves it). Values are checked against the parameters; presets cannot be changed. Enforced policies check the rendered definition. Compose templates become a stack named name; Kubernetes templates are applied with server-side apply in namespace (default: name), created when missing, on clusters connected with credentials.

        ``POST /api/templates/deploy`` · requires any role.
        Body schema: ``AppDeployInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/templates/deploy", None, body)

    def list_application_deployments(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List application deployments.

        Your own deployments; administrators see everyone's. Removed deployments are kept for 7 days. execution is the state of the latest execution.

        ``GET /api/templates/deployments`` · requires any role.
        """
        return self.call("GET", "/api/templates/deployments", query, None)

    def remove_application(self, id: str) -> Any:
        """Remove an application.

        The requester or an administrator. Withdraws a pending request, or takes the application down: Compose down (volumes are kept) and the stack forgotten, or the Kubernetes objects deleted.

        ``DELETE /api/templates/deployments/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/templates/deployments/{id}", {"id": id}), None, None)

    def approve_application_deployment(self, id: str) -> Any:
        """Approve an application deployment.

        Deploys a pending self-service request as the approving administrator.

        ``POST /api/templates/deployments/{id}/approve`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/templates/deployments/{id}/approve", {"id": id}), None, None)

    def reject_application_deployment(self, id: str, body: Any) -> Any:
        """Reject an application deployment.

        note tells the requester why.

        ``POST /api/templates/deployments/{id}/reject`` · requires administrator.
        Body schema: ``AppReject`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/templates/deployments/{id}/reject", {"id": id}), None, body)

    def list_core_add_ons(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Core add-ons.

        The add-on catalog (version changes with any entry): optional services WeManageIt deploys and uses itself, unlike plugins, which manage an outside product. Each entry has what it improves, its footprint, upstream links, images pinned by digest, its Compose definition and parameters, integration (state available, partial, planned or none; usedBy lists the Core features that consume it; design is the repository path of a planned integration's design), and its installations. status is not-installed or the most pressing installation status: unhealthy, installing, pending, installed or running, from the deployment's execution and its stack's containers (read from each server for at most 5 seconds).

        ``GET /api/addons`` · requires administrator.
        """
        return self.call("GET", "/api/addons", query, None)

    def get_core_add_on(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Get a Core add-on.

        One catalog entry with its installations and their status.

        ``GET /api/addons/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/addons/{id}", {"id": id}), query, None)

    def install_core_add_on(self, id: str, body: Any) -> Any:
        """Install a Core add-on.

        Deploys the add-on's pinned Compose definition as a stack named name (default wmi-<id>) on a Docker environment, as an application deployment: values are checked against the parameters and sealed, enforced governance policies check the rendered definition, and the deploy runs as an execution. Generated secrets left empty are generated (hex) and never returned; entered ones need 16 characters without $, quotes or backslashes. Values are redacted in the audit trail. 409 when a stack of that name exists.

        ``POST /api/addons/{id}/install`` · requires administrator.
        Body schema: ``AddonInstallInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/addons/{id}/install", {"id": id}), None, body)

    def get_core_s_use_of_valkey(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Get Core's use of Valkey.

        Whether Core uses the Valkey add-on for state its replicas share (sign-in rate limits, live-update events, execution wake-ups) and this Core's connection: state is off, not-installed, connecting, connected or unreachable. While connected it carries the server's version, memory used and limit (bytes), memory policy, append-only persistence, client count, and the Cores connected to it. configured is true when Core's own Valkey is set in its environment (VALKEY_ADDR or VALKEY_URL, required from this version): Core then always uses it, for that state and for its cache of each Server's state (docs/CACHE.md), and the setting cannot be changed here.

        ``GET /api/addons/valkey/core`` · requires administrator.
        """
        return self.call("GET", "/api/addons/valkey/core", query, None)

    def set_core_s_use_of_valkey(self, body: Any) -> Any:
        """Set Core's use of Valkey.

        Turns Core's use of the Valkey add-on on or off. installation picks the installation (default: the first); address (host:port) overrides its address for replicas that reach it another way. Every Core applies it within 10 seconds, this one at once. Audited as addon.valkey.configure. 409 when Core's Valkey is configured in its environment.

        ``PUT /api/addons/valkey/core`` · requires administrator.
        Body schema: ``ValkeyInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/addons/valkey/core", None, body)

    def update_core_add_on_in_place(self, id: str, installation: str, body: Any) -> Any:
        """Update a Core add-on in place.

        Redeploys the same stack with changed settings and the add-on's current definition and image; values left out keep what they were and generated secrets stay. Settings WeManageIt provides (the Alloy Gateway's configuration and tokens) are made again and the old tokens revoked. Not for add-ons with their own lifecycle (OpenBao). jobId is the execution deploying it.

        ``PUT /api/addons/{id}/installations/{installation}`` · requires administrator.
        Body schema: ``AddonUpdateInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("PUT", self._path("/api/addons/{id}/installations/{installation}", {"id": id, "installation": installation}), None, body)

    def uninstall_core_add_on(self, id: str, installation: str) -> Any:
        """Uninstall a Core add-on.

        Takes the stack down (Compose down; volumes are kept) and forgets it, or withdraws a pending deployment. jobId is the execution taking it down.

        ``DELETE /api/addons/{id}/installations/{installation}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/addons/{id}/installations/{installation}", {"id": id, "installation": installation}), None, None)

    def list_agent_trust_anchors(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List agent trust anchors.

        The authorities whose agent certificates Core accepts (built-in, and step-ca's root and intermediates once the step-ca add-on issues them), with how many Servers hold an unexpired certificate from each, how far Servers have moved to step-ca (migration), which authority issues now (built-in, step-ca, or step-ca-pending while a live Core has not loaded step-ca's anchors) and renewGraceDays.

        ``GET /api/agents/trust-anchors`` · requires administrator.
        """
        return self.call("GET", "/api/agents/trust-anchors", query, None)

    def retire_or_reactivate_agent_trust_anchor(self, id: str, action: str) -> Any:
        """Retire or reactivate an agent trust anchor.

        action is retire or reactivate. Retiring is refused (409, naming them) while a Server holds an unexpired certificate from the anchor, and for the last active root. After the built-in authority is retired, a renewal while step-ca is unreachable fails and alerts. Needs a recent sign-in (step-up). Audited (agent.trust.anchor.retire, agent.trust.anchor.reactivate).

        ``POST /api/agents/trust-anchors/{id}/{action}`` · requires administrator.
        """
        return self.call("POST", self._path("/api/agents/trust-anchors/{id}/{action}", {"id": id, "action": action}), None, None)

    def ask_servers_to_renew_their_agent_certificates(self, body: Any) -> Any:
        """Ask Servers to renew their agent certificates.

        Servers (by ids, all with tag, or all) renew at their next trust check, within an hour, from the authority that issues now: how Servers move to step-ca. Agents older than this release renew only in their certificate's last 7 days. servers is how many were asked.

        ``POST /api/agents/renewals`` · requires administrator.
        Body schema: ``AgentRenewalInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/agents/renewals", None, body)

    def set_agent_renewal_grace_period(self, body: Any) -> Any:
        """Set the agent renewal grace period.

        days (0–365, default 0 = off): a non-revoked Server whose newest certificate expired at most this many days ago may still renew with it, as when it was switched off. Needs a recent sign-in (step-up). Audited.

        ``PUT /api/agents/renew-grace`` · requires administrator.
        Body schema: ``AgentRenewGrace`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/agents/renew-grace", None, body)

    def read_step_ca_add_on(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the step-ca add-on.

        state is not-installed, not-initialised, ready or unreachable (checked now, at most 5 seconds). Its authorities, Use For switches, how Core reaches it, agent migration progress, issuerReady (false while a live Core has not loaded step-ca's anchors), SSH host counts and revocations not yet reported.

        ``GET /api/addons/step-ca/status`` · requires administrator.
        """
        return self.call("GET", "/api/addons/step-ca/status", query, None)

    def initialise_step_ca_add_on(self, body: Any) -> Any:
        """Initialise the step-ca add-on.

        Reads the installation's root, intermediate and SSH authority keys from its container, writes ca.json with Core's own provisioners (wmi-agents, wmi-ssh; their keys are sealed in Core) and restarts step-ca. On the first initialisation of an installation the recovery kit (password, root fingerprint, SSH authority keys) is returned once; it is redacted in the audit trail. warning is set when step-ca did not answer within a minute. Needs a recent sign-in (step-up). Audited (addon.stepca.init).

        ``POST /api/addons/step-ca/initialise`` · requires administrator.
        Body schema: ``StepCAInitInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/addons/step-ca/initialise", None, body)

    def configure_step_ca_add_on(self, body: Any) -> Any:
        """Configure the step-ca add-on.

        useAgents first trusts step-ca's root and intermediate for agent certificates; Servers move once every live Core has loaded them, as they renew or are asked to. useSsh turns on SSH Logins. agentLifetimeDays 14–30 (default 30) rewrites ca.json and restarts step-ca. access is direct (address, default the installation's) or agent (through the Server's agent tunnel). Needs a recent sign-in (step-up). Audited (addon.stepca.configure).

        ``PUT /api/addons/step-ca/settings`` · requires administrator.
        Body schema: ``StepCASettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/addons/step-ca/settings", None, body)

    def trust_step_ca_s_new_intermediate(self) -> Any:
        """Trust step-ca's new intermediate.

        After rotating the intermediate in step-ca: reads it from the container, checks it is signed by the root Core trusts, and trusts it alongside the old one. Needs a recent sign-in (step-up). Audited.

        ``POST /api/addons/step-ca/intermediate`` · requires administrator.
        """
        return self.call("POST", "/api/addons/step-ca/intermediate", None, None)

    def read_server_s_s_s_h_certificates(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Server's SSH certificates.

        state is none, pending, ready, failed or removed; enabled reports step-ca is used for SSH Logins.

        ``GET /api/servers/{id}/ssh`` · requires any role.
        """
        return self.call("GET", self._path("/api/servers/{id}/ssh", {"id": id}), query, None)

    def set_up_s_s_h_certificates_on_server(self, id: str) -> Any:
        """Set up SSH certificates on a Server.

        The Server must have run install.sh --ssh-certificates (its agent runs with -tunnel). Core signs a host certificate for the Server's host key (pinned on first setup), and its agent writes it with step-ca's user authority and the logins the SSH Login rules allow there, then reloads sshd. Core renews it with a third of its 30 days left. Needs a recent sign-in (step-up). Audited (ssh.host.setup).

        ``POST /api/servers/{id}/ssh`` · requires administrator.
        """
        return self.call("POST", self._path("/api/servers/{id}/ssh", {"id": id}), None, None)

    def configure_server_s_s_s_h_certificates(self, id: str, body: Any) -> Any:
        """Configure a Server's SSH certificates.

        requireSsh allows only SSH Login terminals on the Server (Host Shell terminals are refused and open ones close). Needs a recent sign-in (step-up). Audited.

        ``PUT /api/servers/{id}/ssh`` · requires administrator.
        Body schema: ``SSHHostInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/servers/{id}/ssh", {"id": id}), None, body)

    def remove_s_s_h_certificates_from_server(self, id: str) -> Any:
        """Remove SSH certificates from a Server.

        The agent empties the user authorities and principals, so certificates log in no more; the record stays, marked removed. Needs a recent sign-in (step-up). Audited (ssh.host.remove).

        ``DELETE /api/servers/{id}/ssh`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/servers/{id}/ssh", {"id": id}), None, None)

    def list_s_s_h_login_rules(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List SSH Login rules.

        Who (a user, a group or a role) may log in as which Unix logins, on Servers with any of serverTags (none: every Server).

        ``GET /api/ssh-logins`` · requires administrator.
        """
        return self.call("GET", "/api/ssh-logins", query, None)

    def create_s_s_h_login_rule(self, body: Any) -> Any:
        """Create an SSH Login rule.

        logins are 1–32 Unix login names; root is allowed only where a rule names it. stepUp asks for a recent sign-in before such a login. Servers' principals follow within a minute. Needs a recent sign-in (step-up). Audited (ssh.login.rule.create).

        ``POST /api/ssh-logins`` · requires administrator.
        Body schema: ``SSHLoginRuleInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/ssh-logins", None, body)

    def update_s_s_h_login_rule(self, id: str, body: Any) -> Any:
        """Update an SSH Login rule.

        Needs a recent sign-in (step-up). Audited (ssh.login.rule.update).

        ``PUT /api/ssh-logins/{id}`` · requires administrator.
        Body schema: ``SSHLoginRuleInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/ssh-logins/{id}", {"id": id}), None, body)

    def remove_s_s_h_login_rule(self, id: str) -> Any:
        """Remove an SSH Login rule.

        Servers' principals follow within a minute. Needs a recent sign-in (step-up). Audited (ssh.login.rule.delete).

        ``DELETE /api/ssh-logins/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/ssh-logins/{id}", {"id": id}), None, None)

    def list_my_s_s_h_logins_on_server(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List my SSH Logins on a Server.

        server is the Server's ID. The logins the caller may use there, whether SSH Logins are enabled and the Server is set up, and requireSsh.

        ``GET /api/ssh-logins/mine`` · requires any role.
        """
        return self.call("GET", "/api/ssh-logins/mine", query, None)

    def list_container_registries(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List container registries.

        Passwords, tokens and CA certificates are never returned; secretFile shows only the path on Core.

        ``GET /api/registries`` · requires administrator.
        """
        return self.call("GET", "/api/registries", query, None)

    def create_container_registry(self, body: Any) -> Any:
        """Create a container registry.

        provider dockerhub, ghcr, quay, gitlab, google, azure, ecr or custom. Give secret (stored encrypted) or secretFile (read on Core when used). environmentIds and groupIds (environment groups) limit the registry to those environments; both empty applies everywhere. An environment's own registry wins over a group's, which wins over a global one. One registry per address and scope.

        ``POST /api/registries`` · requires administrator.
        Body schema: ``ContainerRegistryInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/registries", None, body)

    def update_container_registry(self, id: str, body: Any) -> Any:
        """Update a container registry.

        Current version required. Omit secret or ca to keep them; an empty ca removes it. Send secretFile again to keep a file-based secret.

        ``PUT /api/registries/{id}`` · requires administrator.
        Body schema: ``ContainerRegistryInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/registries/{id}", {"id": id}), None, body)

    def delete_container_registry(self, id: str, body: Any) -> Any:
        """Delete a container registry.

        Current version required. Later pulls of matching images go without credentials.

        ``DELETE /api/registries/{id}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/registries/{id}", {"id": id}), None, body)

    def test_container_registry(self, id: str) -> Any:
        """Test a container registry.

        Signs in to the registry API from Core with the stored credentials; returns 502 with the reason when sign-in fails.

        ``POST /api/registries/{id}/test`` · requires administrator.
        """
        return self.call("POST", self._path("/api/registries/{id}/test", {"id": id}), None, None)

    def list_registry_repositories(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List registry repositories.

        Uses the registry catalog, the Docker Hub account or Amazon ECR. Registries that do not list repositories return browsable=false; read tags for a known repository instead.

        ``GET /api/registries/{id}/repositories`` · requires administrator.
        """
        return self.call("GET", self._path("/api/registries/{id}/repositories", {"id": id}), query, None)

    def list_repository_tags(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List repository tags.

        Query repository=team/app. image is the reference to pull. At most 10 pages of 1000 tags.

        ``GET /api/registries/{id}/tags`` · requires administrator.
        """
        return self.call("GET", self._path("/api/registries/{id}/tags", {"id": id}), query, None)

    def list_procedures(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Procedures.

        workspace filters by workspace ID.

        ``GET /api/procedures`` · requires administrator.
        """
        return self.call("GET", "/api/procedures", query, None)

    def list_procedure_targets(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Procedure targets.

        ``GET /api/procedures/targets`` · requires administrator.
        """
        return self.call("GET", "/api/procedures/targets", query, None)

    def create_procedure(self, body: Any) -> Any:
        """Create a Procedure.

        Stages run sequentially; steps in a stage run in parallel. workspaceId places it (the default workspace when empty); names are unique per workspace.

        ``POST /api/procedures`` · requires administrator.
        Body schema: ``Procedure`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/procedures", None, body)

    def update_procedure(self, id: str, body: Any) -> Any:
        """Update a Procedure.

        Current version required.

        ``PUT /api/procedures/{id}`` · requires administrator.
        Body schema: ``Procedure`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/procedures/{id}", {"id": id}), None, body)

    def delete_procedure(self, id: str, body: Any) -> Any:
        """Delete a Procedure.

        Current version required. Moves it to its workspace's trash; 409 while Schedules run it.

        ``DELETE /api/procedures/{id}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/procedures/{id}", {"id": id}), None, body)

    def queue_procedure(self, id: str, body: Any) -> Any:
        """Queue a Procedure.

        Current version required. Resolves immutable target snapshots at submission.

        ``POST /api/procedures/{id}/run`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/procedures/{id}/run", {"id": id}), None, body)

    def rotate_procedure_webhook_secret(self, id: str) -> Any:
        """Rotate a Procedure webhook secret.

        Returned once.

        ``POST /api/procedures/{id}/webhook-secret`` · requires administrator.
        """
        return self.call("POST", self._path("/api/procedures/{id}/webhook-secret", {"id": id}), None, None)

    def read_procedure_child_executions(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Procedure child executions.

        id is the parent job ID.

        ``GET /api/procedures/runs/{id}/children`` · requires administrator.
        """
        return self.call("GET", self._path("/api/procedures/runs/{id}/children", {"id": id}), query, None)

    def list_runbooks(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Runbooks.

        Runbooks in workspaces you belong to that you may read. workspace filters by workspace ID; deleted=true lists deleted Runbooks instead. Definitions are left out; each has its links, last run, open run count and can (run, edit).

        ``GET /api/runbooks`` · requires any role.
        """
        return self.call("GET", "/api/runbooks", query, None)

    def create_runbook(self, body: Any) -> Any:
        """Create a Runbook.

        Workspace developers. name (unique per workspace), description, folderId, workspaceId (the default workspace when empty) and draft (steps). It starts as a draft; publish it to run it.

        ``POST /api/runbooks`` · requires any role.
        Body schema: ``RunbookInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/runbooks", None, body)

    def suggest_runbooks(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Suggest Runbooks.

        incident (ID or number), stack or environment. Published Runbooks linked to it, best match first: alert type, then the Server, Stack or asset, then tags; with its runs. At most 10.

        ``GET /api/runbooks/suggest`` · requires any role.
        """
        return self.call("GET", "/api/runbooks/suggest", query, None)

    def read_runbook(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Runbook.

        With the published definition, the draft and the links.

        ``GET /api/runbooks/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/runbooks/{id}", {"id": id}), query, None)

    def save_runbook(self, id: str, body: Any) -> Any:
        """Save a Runbook.

        Workspace developers. name, description, folderId and draft (null keeps the draft). Current version required; 409 when it changed.

        ``PUT /api/runbooks/{id}`` · requires any role.
        Body schema: ``RunbookInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/runbooks/{id}", {"id": id}), None, body)

    def delete_runbook(self, id: str, body: Any) -> Any:
        """Delete a Runbook.

        Marks it deleted: it, its versions and its runs are kept, and it can be restored. Current version required.

        ``DELETE /api/runbooks/{id}`` · requires any role.
        Body schema: ``RunbookVersionRef`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/runbooks/{id}", {"id": id}), None, body)

    def restore_runbook(self, id: str, body: Any) -> Any:
        """Restore a Runbook.

        Current version required.

        ``POST /api/runbooks/{id}/restore`` · requires any role.
        Body schema: ``RunbookVersionRef`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/runbooks/{id}/restore", {"id": id}), None, body)

    def discard_runbook_s_draft(self, id: str, body: Any) -> Any:
        """Discard a Runbook's draft.

        Current version required.

        ``DELETE /api/runbooks/{id}/draft`` · requires any role.
        Body schema: ``RunbookVersionRef`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/runbooks/{id}/draft", {"id": id}), None, body)

    def publish_runbook_s_draft(self, id: str, body: Any) -> Any:
        """Publish a Runbook's draft.

        Workspace developers. The draft becomes the next version, with changeNote. Runs keep the version they started on. Current version required.

        ``POST /api/runbooks/{id}/publish`` · requires any role.
        Body schema: ``RunbookPublish`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/runbooks/{id}/publish", {"id": id}), None, body)

    def list_runbook_s_versions(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a Runbook's versions.

        Newest first, without definitions.

        ``GET /api/runbooks/{id}/versions`` · requires any role.
        """
        return self.call("GET", self._path("/api/runbooks/{id}/versions", {"id": id}), query, None)

    def read_runbook_version(self, id: str, version: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Runbook version.

        ``GET /api/runbooks/{id}/versions/{version}`` · requires any role.
        """
        return self.call("GET", self._path("/api/runbooks/{id}/versions/{version}", {"id": id, "version": version}), query, None)

    def replace_runbook_s_links(self, id: str, body: Any) -> Any:
        """Replace a Runbook's links.

        Workspace developers. links [{kind, ref}]: environment (a Server ID) and stack (IDs you can read), asset, tag, alert-type and alerter. At most 50. Links say where it is offered and what Alerter notifications link to.

        ``PUT /api/runbooks/{id}/links`` · requires any role.
        Body schema: ``RunbookLinks`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/runbooks/{id}/links", {"id": id}), None, body)

    def start_runbook_run(self, id: str, body: Any) -> Any:
        """Start a Runbook run.

        Workspace operators. title (defaults to the Runbook, subject and incident), subjectKind environment or stack with subjectId (readable to you), incident (ID or number, readable to you). draft=true test-runs the draft (developers; never attached to an incident). 409 when nothing is published or the change calendar freezes it.

        ``POST /api/runbooks/{id}/runs`` · requires any role.
        Body schema: ``RunbookStart`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/runbooks/{id}/runs", {"id": id}), None, body)

    def list_runbook_runs(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Runbook runs.

        runbook, incident, subjectKind and subjectId, state (running, completed, failed, abandoned), workspace, limit (1–200, default 50). Newest first; test runs only with runbook.

        ``GET /api/runbook-runs`` · requires any role.
        """
        return self.call("GET", "/api/runbook-runs", query, None)

    def read_runbook_run(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Runbook run.

        id is the UUID or the number (RUN-12 or 12). With the definition it runs, every step's state, attempts, participants and can (act, run).

        ``GET /api/runbook-runs/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/runbook-runs/{id}", {"id": id}), query, None)

    def read_run_step_s_output(self, id: str, step: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Run step's output.

        The masked output of the step's execution: live while it runs, the last 64 KiB afterwards. For those who may read the item it ran, or ran it.

        ``GET /api/runbook-runs/{id}/steps/{step}/output`` · requires any role.
        """
        return self.call("GET", self._path("/api/runbook-runs/{id}/steps/{step}/output", {"id": id, "step": step}), query, None)

    def act_on_runbook_step(self, id: str, step: str, action: str, body: Any) -> Any:
        """Act on a Runbook step.

        action done (Instructions), answer (Checks: answer, note), input (Inputs: values; secret fields take a shared value's name), run (Run steps, as you, with your access; the change calendar may refuse), approval (ask for an Approval step's approval), retry (a failed step; the attempt is kept), cancel (a running step or a waiting approval), skip (note required unless optional) or assign (user). rev guards against stale writes (409). Responders on the run's incident may do manual steps as viewers.

        ``POST /api/runbook-runs/{id}/steps/{step}/{action}`` · requires any role.
        Body schema: ``RunbookStepInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/runbook-runs/{id}/steps/{step}/{action}", {"id": id, "step": step, "action": action}), None, body)

    def finish_runbook_run(self, id: str, body: Any) -> Any:
        """Finish a Runbook run.

        Completed when every step is done or skipped; failed=true finishes it as failed. note is kept.

        ``POST /api/runbook-runs/{id}/finish`` · requires any role.
        Body schema: ``RunbookFinish`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/runbook-runs/{id}/finish", {"id": id}), None, body)

    def abandon_runbook_run(self, id: str, body: Any) -> Any:
        """Abandon a Runbook run.

        Workspace operators. note (the reason) required. Cancels running steps and waiting approvals.

        ``POST /api/runbook-runs/{id}/abandon`` · requires any role.
        Body schema: ``RunbookFinish`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/runbook-runs/{id}/abandon", {"id": id}), None, body)

    def list_freeze_windows(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List freeze windows.

        archived=true lists archived ones instead. Each has on, the current occurrence and the next.

        ``GET /api/changes/freezes`` · requires any role.
        """
        return self.call("GET", "/api/changes/freezes", query, None)

    def create_freeze_window(self, body: Any) -> Any:
        """Create a freeze window.

        Administrators and the Change management right. title, schedule (strategy manual, single, recurring-interval, recurring-weekday, recurring-day-of-month or cron, as planned maintenance), scope (everything, or servers, stacks, tags, environments: Server tags env:<name>), classes (deploys, updates, remediation, restores, automation, runbooks, other; empty is all; new freezes leave restores out), appliesTo (all or automatic), mode (block, approval or warn), deferred (wait or skip, for automatic changes), approval (workspace, groups, roles, allowSelf, expiresHours, passMinutes) and override (allowed, maxMinutes, requireIncident).

        ``POST /api/changes/freezes`` · requires administrator.
        Body schema: ``FreezeInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/changes/freezes", None, body)

    def list_freeze_windows_on_now(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List the freeze windows on now.

        For banners. Others than administrators see only the Servers and Stacks they may read.

        ``GET /api/changes/freezes/active`` · requires any role.
        """
        return self.call("GET", "/api/changes/freezes/active", query, None)

    def read_freeze_window(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a freeze window.

        ``GET /api/changes/freezes/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/changes/freezes/{id}", {"id": id}), query, None)

    def save_freeze_window(self, id: str, body: Any) -> Any:
        """Save a freeze window.

        Administrators and the Change management right. As creating; version required, 409 when it changed or was archived.

        ``PUT /api/changes/freezes/{id}`` · requires administrator.
        Body schema: ``FreezeInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/changes/freezes/{id}", {"id": id}), None, body)

    def archive_freeze_window(self, id: str) -> Any:
        """Archive a freeze window.

        Administrators and the Change management right. Freezes are never deleted, so the ledger keeps naming them.

        ``POST /api/changes/freezes/{id}/archive`` · requires administrator.
        """
        return self.call("POST", self._path("/api/changes/freezes/{id}/archive", {"id": id}), None, None)

    def restore_freeze_window(self, id: str) -> Any:
        """Restore a freeze window.

        Administrators and the Change management right.

        ``POST /api/changes/freezes/{id}/restore`` · requires administrator.
        """
        return self.call("POST", self._path("/api/changes/freezes/{id}/restore", {"id": id}), None, None)

    def check_change_against_freeze_windows(self, body: Any) -> Any:
        """Check a change against freeze windows.

        kind (an execution kind such as compose.deploy) or class, with the servers and stacks it touches. outcome is allow, warn, block or approval, with the freezes, until, reason, canOverride and, for approval, change (the body of a change request). Nothing is recorded. Refused executions answer 423 (blocked) or 409 (approval-required) with the same decision.

        ``POST /api/changes/check`` · requires any role.
        Body schema: ``ChangeCheck`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/changes/check", None, body)

    def read_change_calendar(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the change calendar.

        from and to (dates or RFC 3339 times, at most 92 days; the last and next week by default), servers, stacks and classes filter (comma-separated), sources (events, planned, bands). Past changes from the ledger, planned changes (Schedules, runs waiting for a window, waiting GitOps automations, open Runbook runs) with what a freeze will do to them, freeze occurrences, maintenance and allow windows, change requests and overrides. Changes touching what you cannot read are left out.

        ``GET /api/changes/calendar`` · requires any role.
        """
        return self.call("GET", "/api/changes/calendar", query, None)

    def list_changes(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List changes.

        The ledger, newest first: allowed, warned, approved, overridden, blocked, deferred and skipped changes. before (the at of the last one seen), limit (1–500, default 100), decision, servers, stacks, classes.

        ``GET /api/changes/events`` · requires any role.
        """
        return self.call("GET", "/api/changes/events", query, None)

    def list_change_requests(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List change requests.

        state filters. Yours, and those touching only what you may read.

        ``GET /api/changes/requests`` · requires any role.
        """
        return self.call("GET", "/api/changes/requests", query, None)

    def ask_to_make_change_during_freeze(self, body: Any) -> Any:
        """Ask to make a change during a freeze.

        The change a refusal described (its decision.change) and reason (10 to 2000 characters). Opens an approval of kind change with the freeze's approvers; once approved, the same change may be started once within the freeze's pass time. 409 when no freeze holds it for approval now.

        ``POST /api/changes/requests`` · requires any role.
        Body schema: ``ChangeRequestInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/changes/requests", None, body)

    def cancel_change_request(self, id: str) -> Any:
        """Cancel a change request.

        The requester or an administrator; closes its approval.

        ``POST /api/changes/requests/{id}/cancel`` · requires any role.
        """
        return self.call("POST", self._path("/api/changes/requests/{id}/cancel", {"id": id}), None, None)

    def list_freeze_overrides(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List freeze overrides.

        active=true lists those on now.

        ``GET /api/changes/overrides`` · requires any role.
        """
        return self.call("GET", "/api/changes/overrides", query, None)

    def override_freeze_windows(self, body: Any) -> Any:
        """Override freeze windows.

        Emergency override: administrators (unless duties are separated) and the Freeze override right. freezeIds (empty: every blocking freeze on now that overlaps scope), scope, classes, minutes (up to the freezes' maximum, default 60), reason (10 to 2000 characters) and incident (ID or number; required when a freeze says so). Audited, sent to Alerters (alert type change_freeze) and the incident's timeline.

        ``POST /api/changes/overrides`` · requires administrator.
        Body schema: ``ChangeOverrideInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/changes/overrides", None, body)

    def revoke_freeze_override(self, id: str) -> Any:
        """Revoke a freeze override.

        Administrators and the Freeze override right. Ends it now.

        ``POST /api/changes/overrides/{id}/revoke`` · requires administrator.
        """
        return self.call("POST", self._path("/api/changes/overrides/{id}/revoke", {"id": id}), None, None)

    def say_whether_action_makes_changes(self, id: str, body: Any) -> Any:
        """Say whether an Action makes changes.

        makesChanges (true by default). Runs of Actions that do not make changes are never held by freeze windows.

        ``PUT /api/changes/actions/{id}`` · requires administrator.
        Body schema: ``ChangeAction`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/changes/actions/{id}", {"id": id}), None, body)

    def read_your_calendar_subscription(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read your calendar subscription.

        Whether you have an iCal feed token, its last four characters (hint), when it was made and last used, and the kinds and classes a feed can be limited to. The token itself is never shown again.

        ``GET /api/changes/ical-token`` · requires any role.
        """
        return self.call("GET", "/api/changes/ical-token", query, None)

    def make_your_calendar_subscription(self) -> Any:
        """Make your calendar subscription.

        Makes your iCal feed token and its address (url), shown once; WeManageIt keeps only a hash. Making one again revokes the old one (regenerate). Audited (change.ical_token.create or change.ical_token.regenerate). Treat the address as a secret: it can appear in calendar app and proxy logs.

        ``POST /api/changes/ical-token`` · requires any role.
        """
        return self.call("POST", "/api/changes/ical-token", None, None)

    def revoke_your_calendar_subscription(self) -> Any:
        """Revoke your calendar subscription.

        The feed address stops working at once. 404 when you have none. Audited (change.ical_token.revoke).

        ``POST /api/changes/ical-token/revoke`` · requires any role.
        """
        return self.call("POST", "/api/changes/ical-token/revoke", None, None)

    def list_calendar_subscriptions(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List calendar subscriptions.

        Every live iCal feed token: owner, hint, when it was made and last used.

        ``GET /api/changes/ical-tokens`` · requires administrator.
        """
        return self.call("GET", "/api/changes/ical-tokens", query, None)

    def revoke_calendar_subscription(self, id: str) -> Any:
        """Revoke a calendar subscription.

        Administrators revoke anyone's iCal feed token. 404 when it is already revoked. Audited (change.ical_token.revoke).

        ``POST /api/changes/ical-tokens/{id}/revoke`` · requires administrator.
        """
        return self.call("POST", self._path("/api/changes/ical-tokens/{id}/revoke", {"id": id}), None, None)

    def list_flows(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Flows.

        workspace filters by workspace ID. Definitions are omitted; each Flow has its latest run. Workspace members see the Flows they may read, and access says what the caller may do with each: read, run or write.

        ``GET /api/flows`` · requires administrator.
        """
        return self.call("GET", "/api/flows", query, None)

    def create_flow(self, body: Any) -> Any:
        """Create a Flow.

        kind is openflow (the default, with definition, an OpenFlow document) or graph (with graph: nodes, connections, positions and settings; GET /api/flows/node-types lists the node types). Saving checks it and resolves its Actions, subflows and inline scripts' runtime settings; 400 lists every problem. workspaceId places it; names are unique per workspace. Every save keeps a version (GET /api/flows/{id}/versions).

        ``POST /api/flows`` · requires administrator.
        Body schema: ``FlowInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/flows", None, body)

    def list_flow_step_languages(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Flow step languages.

        OpenFlow languages and the Action runtimes they run on.

        ``GET /api/flows/languages`` · requires administrator.
        """
        return self.call("GET", "/api/flows/languages", query, None)

    def summarize_flow_insights(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Summarize Flow insights.

        Workspace members see the Flows they may read. Production runs that ended in a period (24h, 7d the default, or 30d) and the period before it: runs by state, average running time (time waiting for an Approval is left out) and time saved, in total and for each Flow that ran. Each retry attempt is a run; tests are not counted. workspace filters by workspace ID. Counted hourly, so a period starts on the hour.

        ``GET /api/flows/insights`` · requires administrator.
        """
        return self.call("GET", "/api/flows/insights", query, None)

    def check_flow_definition(self, body: Any) -> Any:
        """Check a Flow definition.

        Problems that would stop it saving or running; empty when there are none.

        ``POST /api/flows/check`` · requires administrator.
        Body schema: ``FlowCheck`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/flows/check", None, body)

    def test_flow_definition(self, body: Any) -> Any:
        """Test a Flow definition.

        Runs a definition without saving it, as a test run: mocked steps, and graph nodes with pinned data, return their pinned results. flowId names the saved Flow it belongs to, if any. For a graph, destination runs only the nodes that node depends on, and it; reuse (an earlier run of flowId, with destination) gives the nodes before it that run's results, so only the ones without one run again, along with the nodes that changed since that run (type, parameters, credentials, settings, pinned data or incoming connections) and the ones after them. changedOnly, with reuse and no destination, runs the whole Flow that way. With reuse the response adds changed and stale: the node IDs that run again.

        ``POST /api/flows/test`` · requires administrator.
        Body schema: ``FlowTest`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/flows/test", None, body)

    def read_open_flow_document(self, body: Any) -> Any:
        """Read an OpenFlow document.

        Parses OpenFlow JSON or YAML for importing, with the problems found.

        ``POST /api/flows/openflow`` · requires administrator.
        Body schema: ``FlowText`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/flows/openflow", None, body)

    def read_flow(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Flow.

        With its definition; inline scripts are encrypted at rest.

        ``GET /api/flows/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}", {"id": id}), query, None)

    def update_flow(self, id: str, body: Any) -> Any:
        """Update a Flow.

        Current version required.

        ``PUT /api/flows/{id}`` · requires administrator.
        Body schema: ``FlowInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/flows/{id}", {"id": id}), None, body)

    def set_flow_s_time_saved(self, id: str, body: Any) -> Any:
        """Set a Flow's time saved.

        savedMinutes is the time each successful production run saves, 0 to 10080 minutes in tenths of a minute; null clears it. It is not part of a version, and counts for runs that end from now on.

        ``PUT /api/flows/{id}/insights`` · requires administrator.
        Body schema: ``FlowSavedTime`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/flows/{id}/insights", {"id": id}), None, body)

    def delete_flow(self, id: str, body: Any) -> Any:
        """Delete a Flow.

        Current version required. Moves it to its workspace's trash; 409 while Schedules run it.

        ``DELETE /api/flows/{id}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/flows/{id}", {"id": id}), None, body)

    def export_flow(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Export a Flow.

        The OpenFlow document; ?format=yaml returns YAML. 409 for a graph Flow (GET /api/flows/{id}/graph).

        ``GET /api/flows/{id}/openflow`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/openflow", {"id": id}), query, None)

    def run_flow(self, id: str, body: Any) -> Any:
        """Run a Flow.

        Current version required. input is checked against the Flow's schema (400 lists what is wrong). Script and Action steps run as child executions. An OpenFlow Flow runs one at a time; a graph Flow up to its settings.concurrency (default 10), and 409 when that many are running.

        ``POST /api/flows/{id}/run`` · requires administrator.
        Body schema: ``FlowRunInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/flows/{id}/run", {"id": id}), None, body)

    def run_flow_and_wait_for_its_result(self, id: str, body: Any) -> Any:
        """Run a Flow and wait for its result.

        Waits up to timeoutSeconds (default 60, at most 300): 200 with the result when the run finished, or with the early result (early true) when its early-return step finished; 202 with the job otherwise.

        ``POST /api/flows/{id}/call`` · requires administrator.
        Body schema: ``FlowCall`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/flows/{id}/call", {"id": id}), None, body)

    def list_flow_runs(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Flow runs.

        Newest first, 50 at a time; before is the run number to list from. state is failed, running or waiting. q searches the runs' saved (masked) node outputs and errors in the last 30 days (older=1: all of them), at least 3 characters; field:value matches a field of the items exactly. Each run found says where it matched. One search at a time per user (429).

        ``GET /api/flows/{id}/runs`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/runs", {"id": id}), query, None)

    def list_graph_node_types(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List graph node types.

        The nodes a graph Flow can use: type, version, title, group, parameters, credential slots, and whether a node runs per item or as a child execution.

        ``GET /api/flows/node-types`` · requires administrator.
        """
        return self.call("GET", "/api/flows/node-types", query, None)

    def load_plugin_node_parameter_s_choices(self, body: Any) -> Any:
        """Load a plugin node parameter's choices.

        Plugin API 7: the choices of an options parameter with optionsFrom, for the node type and parameter given, from the plugin's handler or declarative request with the node's parameters and credentials (search and cursor page them; up to 1000 a page). Needs edit access to the Flow, or to the workspace for a new Flow. Secrets are never returned.

        ``POST /api/flows/node-options`` · requires administrator.
        Body schema: ``FlowNodeOptionsInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/flows/node-options", None, body)

    def read_webhook_trigger_node_s_address(self, id: str, node: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a webhook trigger node's address.

        Plugin API 7: the public address a saved webhook trigger node receives on, and its subscription state (subscribe, subscribed, unsubscribe) and last error. The secret is never returned.

        ``GET /api/flows/{id}/nodes/{node}/hook`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/nodes/{node}/hook", {"id": id, "node": node}), query, None)

    def read_listener_trigger_node_s_state(self, id: str, node: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a listener trigger node's state.

        A saved Kafka, RabbitMQ or MQTT trigger node's listener: its status (connecting, connected, retrying or stopped), last error, how many messages started runs, and when it connected and last took a message. Needs edit access to the Flow; 404 until the Flow is saved with the node.

        ``GET /api/flows/{id}/nodes/{node}/listener`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/nodes/{node}/listener", {"id": id, "node": node}), query, None)

    def make_webhook_trigger_node_s_secret(self, id: str, node: str) -> Any:
        """Make a webhook trigger node's secret.

        Plugin API 7: replaces the node's webhook secret at once and returns it once, with the address; a subscribed node subscribes again with it. Needs a recent sign-in. Audited as flow.hook.rotate.

        ``POST /api/flows/{id}/nodes/{node}/hook/secret`` · requires administrator.
        """
        return self.call("POST", self._path("/api/flows/{id}/nodes/{node}/hook/secret", {"id": id, "node": node}), None, None)

    def read_flow_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Flow settings.

        privateHosts: host names and addresses on private networks that HTTP Request nodes may call without a Credential. Cloud metadata addresses are always refused. binary: where items' files are kept (store local, or s3 with an S3 Backup Repository and a prefix, default wmi-flow-binary) and the largest file (maxFileMiB, 1 to 512, default 256) and total a run may write (maxRunMiB, 16 to 8192, default 1024). binaryUsage (files and stored bytes) and s3Repositories are read-only.

        ``GET /api/flows/settings`` · requires administrator.
        """
        return self.call("GET", "/api/flows/settings", query, None)

    def test_binary_data_store(self, body: Any) -> Any:
        """Test a binary data store.

        Writes, reads back and removes a small encrypted file in the store given, before it is saved. ok false with a message when that fails; 400 when the settings are not valid.

        ``POST /api/flows/settings/binary/test`` · requires administrator.
        Body schema: ``FlowBinarySettings`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/flows/settings/binary/test", None, body)

    def save_flow_settings(self, body: Any) -> Any:
        """Save Flow settings.

        Up to 50 private hosts, as host names or addresses without ports or paths. The binary settings replace the saved ones; an S3 store must name a Backup Repository of kind S3 that Core can connect to. Files already kept stay in the store they were written to. Audited.

        ``PUT /api/flows/settings`` · requires administrator.
        Body schema: ``FlowSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/flows/settings", None, body)

    def read_webhook_or_form_node_s_test_event(self, id: str, node: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Webhook or Form node's test event.

        Whether the node listens for a test event, until when, its test URL (below /r/test for a Webhook, /form/<path>?test=1 for a Form) and the event's item once one arrived. 404 until the Flow is saved with the node; 400 for a Chat node.

        ``GET /api/flows/{id}/nodes/{node}/listen`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/nodes/{node}/listen", {"id": id, "node": node}), query, None)

    def listen_for_webhook_or_form_node_s_test_event(self, id: str, node: str) -> Any:
        """Listen for a Webhook or Form node's test event.

        For two minutes the first request to the test URL (or the first submission of the test form) is kept as the node's item, to pin, and starts no run. The route's authentication applies.

        ``POST /api/flows/{id}/nodes/{node}/listen`` · requires administrator.
        """
        return self.call("POST", self._path("/api/flows/{id}/nodes/{node}/listen", {"id": id, "node": node}), None, None)

    def read_chat_node_s_chat(self, id: str, node: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Chat node's chat.

        Its path below /chat, whether it is public and has a public token, and whether it is on. 404 until the Flow is saved with the node.

        ``GET /api/flows/{id}/nodes/{node}/chat`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/nodes/{node}/chat", {"id": id, "node": node}), query, None)

    def make_public_chat_s_token(self, id: str, node: str) -> Any:
        """Make a public chat's token.

        A new pub_ token for the hosted page (?token=) and the widget (data-token), shown once and kept as a digest; the old one stops working. Write access to the Flow; audited as flow.chat.token.rotate.

        ``POST /api/flows/{id}/nodes/{node}/chat-token`` · requires administrator.
        """
        return self.call("POST", self._path("/api/flows/{id}/nodes/{node}/chat-token", {"id": id, "node": node}), None, None)

    def read_workspace_s_a_i_usage(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a workspace's AI usage.

        workspaceId (required) and month (YYYY-MM, this month by default, in UTC). Calls, tokens and cost of Flows' AI nodes by provider and model, and each provider's spend against the instance's and the workspace's monthly limits; calls stop at the lower. Members of the workspace only.

        ``GET /api/flows/ai/usage`` · requires administrator.
        """
        return self.call("GET", "/api/flows/ai/usage", query, None)

    def set_workspace_s_a_i_limit(self, body: Any) -> Any:
        """Set a workspace's AI limit.

        A monthly spending cap (monthlyUsd) and token budget (monthlyTokens) for one provider; null removes one. scope instance is for instance administrators; scope workspace for the workspace's Admins, and only the lower of the two applies. Alerters hear at 80% and 100%. Audited as ai.limits.update.

        ``PUT /api/flows/ai/limits`` · requires administrator.
        Body schema: ``FlowAILimitInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/flows/ai/limits", None, body)

    def list_a_i_model_prices(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List AI model prices.

        Dollars per million tokens: the built-in prices of Claude models, and the prices instance administrators set, which win. Calls of a model without a price count tokens only.

        ``GET /api/flows/ai/prices`` · requires administrator.
        """
        return self.call("GET", "/api/flows/ai/prices", query, None)

    def price_a_i_model(self, body: Any) -> Any:
        """Price an AI model.

        Instance administrators only. reset goes back to the built-in price (or none), keeping the custom price archived. Audited as ai.prices.update.

        ``PUT /api/flows/ai/prices`` · requires administrator.
        Body schema: ``FlowAIPriceInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/flows/ai/prices", None, body)

    def list_flow_s_evaluations(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a Flow's evaluations.

        Its datasets of test cases with their checks, case counts and last run. Read access to the Flow.

        ``GET /api/flows/{id}/evaluations`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/evaluations", {"id": id}), query, None)

    def create_evaluation(self, id: str, body: Any) -> Any:
        """Create an evaluation.

        A name, a target (flow, or the ID of an AI Agent or LLM Call node), checks (up to 20: equals, contains, regex, includes, number, duration, judge; each with a weight), a pass mark (0.8 by default), nodes allowed to run although they change things, and the judge's Credential and model. Write access; audited as flow.evaluation.create.

        ``POST /api/flows/{id}/evaluations`` · requires administrator.
        Body schema: ``FlowEvaluationInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/flows/{id}/evaluations", {"id": id}), None, body)

    def read_evaluation(self, id: str, evaluation: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an evaluation.

        Read access to the Flow.

        ``GET /api/flows/{id}/evaluations/{evaluation}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/evaluations/{evaluation}", {"id": id, "evaluation": evaluation}), query, None)

    def save_evaluation(self, id: str, evaluation: str, body: Any) -> Any:
        """Save an evaluation.

        Write access; audited as flow.evaluation.update.

        ``PUT /api/flows/{id}/evaluations/{evaluation}`` · requires administrator.
        Body schema: ``FlowEvaluationInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/flows/{id}/evaluations/{evaluation}", {"id": id, "evaluation": evaluation}), None, body)

    def archive_evaluation(self, id: str, evaluation: str) -> Any:
        """Archive an evaluation.

        Hides it with its cases and runs; nothing is deleted. Write access; audited as flow.evaluation.archive.

        ``POST /api/flows/{id}/evaluations/{evaluation}/archive`` · requires administrator.
        """
        return self.call("POST", self._path("/api/flows/{id}/evaluations/{evaluation}/archive", {"id": id, "evaluation": evaluation}), None, None)

    def list_evaluation_s_cases(self, id: str, evaluation: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List an evaluation's cases.

        In order, with their input and expected output (kept encrypted). Read access.

        ``GET /api/flows/{id}/evaluations/{evaluation}/cases`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/evaluations/{evaluation}/cases", {"id": id, "evaluation": evaluation}), query, None)

    def add_case(self, id: str, evaluation: str, body: Any) -> Any:
        """Add a case.

        An input item, the expected output and notes; at most 256 KB a case and 500 cases. Write access.

        ``POST /api/flows/{id}/evaluations/{evaluation}/cases`` · requires administrator.
        Body schema: ``FlowEvalCaseInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/flows/{id}/evaluations/{evaluation}/cases", {"id": id, "evaluation": evaluation}), None, body)

    def import_cases(self, id: str, evaluation: str, body: Any) -> Any:
        """Import cases.

        Adds up to 500 cases at once (the Builder reads them from JSON or CSV). Write access.

        ``POST /api/flows/{id}/evaluations/{evaluation}/cases/import`` · requires administrator.
        Body schema: ``FlowEvalCasesImport`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/flows/{id}/evaluations/{evaluation}/cases/import", {"id": id, "evaluation": evaluation}), None, body)

    def add_case_from_execution(self, id: str, evaluation: str, body: Any) -> Any:
        """Add a case from an execution.

        The execution's input becomes the case's input and its result the expected output. The execution must be of this Flow. Write access.

        ``POST /api/flows/{id}/evaluations/{evaluation}/cases/from-run`` · requires administrator.
        Body schema: ``FlowEvalCaseFromRun`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/flows/{id}/evaluations/{evaluation}/cases/from-run", {"id": id, "evaluation": evaluation}), None, body)

    def save_case(self, id: str, evaluation: str, case_id: str, body: Any) -> Any:
        """Save a case.

        Write access.

        ``PUT /api/flows/{id}/evaluations/{evaluation}/cases/{caseId}`` · requires administrator.
        Body schema: ``FlowEvalCaseInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/flows/{id}/evaluations/{evaluation}/cases/{caseId}", {"id": id, "evaluation": evaluation, "caseId": case_id}), None, body)

    def archive_case(self, id: str, evaluation: str, case_id: str) -> Any:
        """Archive a case.

        Nothing is deleted. Write access.

        ``POST /api/flows/{id}/evaluations/{evaluation}/cases/{caseId}/archive`` · requires administrator.
        """
        return self.call("POST", self._path("/api/flows/{id}/evaluations/{evaluation}/cases/{caseId}/archive", {"id": id, "evaluation": evaluation, "caseId": case_id}), None, None)

    def list_evaluation_s_runs(self, id: str, evaluation: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List an evaluation's runs.

        Newest first (at most 100): the version run, state, score, cases passed, time and AI cost. Read access.

        ``GET /api/flows/{id}/evaluations/{evaluation}/runs`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/evaluations/{evaluation}/runs", {"id": id, "evaluation": evaluation}), query, None)

    def run_evaluation(self, id: str, evaluation: str, body: Any) -> Any:
        """Run an evaluation.

        Runs every case against the Flow's current version, or the version given, as test runs labelled Evaluation, 4 at a time and each for at most 10 minutes. Nodes that change things (Actions, Procedures, Server commands, HTTP requests other than GET, sub-Flows, plugin actions) and Approvals and Waits are skipped and pass their items through, unless the evaluation allows them. 409 while one runs. Run access; audited as flow.evaluation.run.

        ``POST /api/flows/{id}/evaluations/{evaluation}/runs`` · requires administrator.
        Body schema: ``FlowEvalRunInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/flows/{id}/evaluations/{evaluation}/runs", {"id": id, "evaluation": evaluation}), None, body)

    def read_evaluation_run(self, id: str, run: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an evaluation run.

        With each case's output, expected output, checks, score and execution. Read access.

        ``GET /api/flows/{id}/evaluation-runs/{run}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/evaluation-runs/{run}", {"id": id, "run": run}), query, None)

    def cancel_evaluation_run(self, id: str, run: str) -> Any:
        """Cancel an evaluation run.

        Stops its executions; the cases done so far keep their results. Run access.

        ``POST /api/flows/{id}/evaluation-runs/{run}/cancel`` · requires administrator.
        """
        return self.call("POST", self._path("/api/flows/{id}/evaluation-runs/{run}/cancel", {"id": id, "run": run}), None, None)

    def list_flow_s_a_i_conversations(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a Flow's AI conversations.

        The conversations its AI Agent nodes remember, newest first (at most 500): node, session ID, turns and the last one's time. Message contents are never listed. Read access to the Flow.

        ``GET /api/flows/{id}/ai-sessions`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/ai-sessions", {"id": id}), query, None)

    def clear_a_i_conversation(self, id: str, body: Any) -> Any:
        """Clear an AI conversation.

        An AI Agent node's conversation (sessionId), or all of its conversations, start afresh. The turns are archived, not deleted. Run access to the Flow; audited as flow.ai.memory.clear.

        ``POST /api/flows/{id}/ai-sessions/clear`` · requires administrator.
        Body schema: ``FlowAIClear`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/flows/{id}/ai-sessions/clear", {"id": id}), None, body)

    def list_workspace_s_vector_stores(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a workspace's vector stores.

        workspaceId (required). The vector stores its Flows fill with Vector Store Insert and search with Vector Store Query: the embedding model and size each holds, its chunks and documents, and whether searches use a pgvector index. pgvector says whether the database has the extension, or why not. Chunk text is never listed. Members of the workspace only.

        ``GET /api/flows/ai/vector-stores`` · requires administrator.
        """
        return self.call("GET", "/api/flows/ai/vector-stores", query, None)

    def archive_vector_store(self, body: Any) -> Any:
        """Archive a vector store.

        store is the store's name or ID. The store and its chunks are archived, never deleted, and its name is free for a new store. Developers of the workspace; audited as flow.ai.vector_store.archive.

        ``POST /api/flows/ai/vector-stores/archive`` · requires administrator.
        Body schema: ``FlowVectorStoreArchive`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/flows/ai/vector-stores/archive", None, body)

    def convert_open_flow_definition_to_graph(self, body: Any) -> Any:
        """Convert an OpenFlow definition to a graph.

        Previews the graph a definition converts to, with problems (what stops it converting: while loops, stop conditions, early return, nested loops) and warnings (what changed on the way). Nothing is saved.

        ``POST /api/flows/convert`` · requires administrator.
        Body schema: ``FlowConvert`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/flows/convert", None, body)

    def convert_flow_to_graph(self, id: str, body: Any) -> Any:
        """Convert a Flow to a graph.

        Converts the saved OpenFlow Flow. With save (and the current version) it replaces the definition, keeping the OpenFlow one as a version; 400 lists the problems when it does not convert, 409 when it is a graph already.

        ``POST /api/flows/{id}/convert`` · requires administrator.
        Body schema: ``FlowConvert`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/flows/{id}/convert", {"id": id}), None, body)

    def export_graph_flow(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Export a graph Flow.

        The graph: nodes, connections, settings, pinned data, notes and groups. 409 for an OpenFlow Flow.

        ``GET /api/flows/{id}/graph`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/graph", {"id": id}), query, None)

    def list_flow_s_versions(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a Flow's versions.

        Every saved version, newest first (at most 200), with its kind, who saved it and when.

        ``GET /api/flows/{id}/versions`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/versions", {"id": id}), query, None)

    def read_flow_version(self, id: str, version: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Flow version.

        With its definition or graph.

        ``GET /api/flows/{id}/versions/{version}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/versions/{version}", {"id": id, "version": version}), query, None)

    def restore_flow_version(self, id: str, version: str, body: Any) -> Any:
        """Restore a Flow version.

        Current version required. Saves the old version's definition as a new version.

        ``POST /api/flows/{id}/versions/{version}/restore`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/flows/{id}/versions/{version}/restore", {"id": id, "version": version}), None, body)

    def read_flow_run(self, job: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Flow run.

        Its steps (loop iterations as id[n]/step, subflow steps as sub>step) with states, attempts, child executions and results, the result and early result, and the definition it ran. A graph run has kind graph, its nodes (path, state, attempts, child executions, item counts per input and output) and the graph it ran.

        ``GET /api/flow-runs/{job}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flow-runs/{job}", {"job": job}), query, None)

    def download_flow_run_s_file(self, job: str, file: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Download a Flow run's file.

        A file in the run's items (an item's binary). An attachment of type application/octet-stream unless inline=1: then images, PDF, audio and video as their type, text-like files (SVG and HTML included) as text/plain, all sandboxed with nosniff. 404 when the run holds no such file.

        ``GET /api/flow-runs/{job}/files/{file}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flow-runs/{job}/files/{file}", {"job": job, "file": file}), query, None)

    def download_pinned_file(self, id: str, file: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Download a pinned file.

        A file in the Flow's pinned data, served like a run's files (inline=1 for previews).

        ``GET /api/flows/{id}/pinned-files/{file}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/pinned-files/{file}", {"id": id, "file": file}), query, None)

    def upload_pinned_file(self, id: str, body: Any) -> Any:
        """Upload a pinned file.

        Multipart form data with the file in the field file, up to the largest file setting. Returns the reference to put in a pinned item's binary; the Flow keeps it while it exists. 413 when the file is too large. Audited.

        ``POST /api/flows/{id}/pinned-files`` · requires administrator.
        Body schema: ``FlowFileUpload`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/flows/{id}/pinned-files", {"id": id}), None, body)

    def read_graph_node_s_items(self, job: str, path: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a graph node's items.

        A finished node's output items (side=input for its input), on one handle (handle, default the first), a page at a time (offset, limit up to 100). Secrets are masked.

        ``GET /api/flow-runs/{job}/nodes/{path}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flow-runs/{job}/nodes/{path}", {"job": job, "path": path}), query, None)

    def list_expression_helpers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List expression helpers.

        What graph Flow expressions ({{ }} in node parameters) can use, for autocomplete: variables ($json, $input, $node and $(), $now, $today, $vars, $flow, $execution), functions, and DateTime and Duration methods, each with its signature, description and the text to insert.

        ``GET /api/flows/expressions/helpers`` · requires administrator.
        """
        return self.call("GET", "/api/flows/expressions/helpers", query, None)

    def read_node_s_expression_context(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a node's expression context.

        Autocomplete data for node (required) of a graph Flow: the fields of $json (its first input) and of every earlier node's output as job (default: the latest run) had them, or the earlier nodes' pinned data, with the expression that reads each; the names of the Shared Values $vars holds (never secrets, never values); and the keys of $flow and $execution. Values are masked and clipped to 80 characters.

        ``GET /api/flows/{id}/expressions/context`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flows/{id}/expressions/context", {"id": id}), query, None)

    def preview_expression(self, id: str, body: Any) -> Any:
        """Preview an expression.

        Evaluates template for node with a run's data (job, default the latest) for input item itemIndex, with the limits runs have. graph previews an unsaved graph. The value comes back masked; error says why there is none.

        ``POST /api/flows/{id}/expressions/evaluate`` · requires administrator.
        Body schema: ``FlowExprEvaluate`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/flows/{id}/expressions/evaluate", {"id": id}), None, body)

    def import_workflow_exported_from_n_8n(self, body: Any) -> Any:
        """Import a workflow exported from n8n.

        Converts the JSON of one workflow exported from n8n (text) into an unsaved graph for the Builder, with what happened to each node: converted, note (converted, with something to check) or unconverted (kept as a disabled placeholder). Credentials are never imported; credentials lists the slots to fill. Nothing runs or is fetched. Developers of the workspace (workspaceId, the default when empty) may; 400 says why the text is not an exported workflow.

        ``POST /api/flows/import/n8n`` · requires administrator.
        Body schema: ``FlowN8nImportInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/flows/import/n8n", None, body)

    def list_flow_templates(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Flow templates.

        The built-in templates and the template library of workspaceId (a query parameter; the default workspace when empty), which the caller must be a member of. archived=true includes archived library templates. needs lists each template's infrastructure and plugin nodes.

        ``GET /api/flow-templates`` · requires administrator.
        """
        return self.call("GET", "/api/flow-templates", query, None)

    def save_flow_as_template(self, body: Any) -> Any:
        """Save a Flow as a template.

        Adds a template to the library of workspaceId, for its developers and admins. Credentials, pinned data, the Error Flow and password fields are left out of the graph. 409 when another template of the workspace has the name.

        ``POST /api/flow-templates`` · requires administrator.
        Body schema: ``FlowTemplateInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/flow-templates", None, body)

    def read_flow_template(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Flow template.

        A built-in template (builtin:<name>) or a library template of a workspace the caller belongs to, with its graph.

        ``GET /api/flow-templates/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/flow-templates/{id}", {"id": id}), query, None)

    def change_flow_template(self, id: str, body: Any) -> Any:
        """Change a Flow template.

        Changes a library template's name, description and category, and its graph when given; version, when not 0, must be the current one (409 otherwise). Built-in and archived templates can't be changed.

        ``PUT /api/flow-templates/{id}`` · requires administrator.
        Body schema: ``FlowTemplateInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/flow-templates/{id}", {"id": id}), None, body)

    def archive_flow_template(self, id: str) -> Any:
        """Archive a Flow template.

        Hides a library template from the gallery. Nothing is deleted; restore shows it again.

        ``POST /api/flow-templates/{id}/archive`` · requires administrator.
        """
        return self.call("POST", self._path("/api/flow-templates/{id}/archive", {"id": id}), None, None)

    def restore_flow_template(self, id: str) -> Any:
        """Restore a Flow template.

        Shows an archived library template again; 409 when another template now has its name.

        ``POST /api/flow-templates/{id}/restore`` · requires administrator.
        """
        return self.call("POST", self._path("/api/flow-templates/{id}/restore", {"id": id}), None, None)

    def list_schedules(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List schedules.

        workspace filters by workspace ID; target=action:<id>, flow:<id> or procedure:<id> lists one item's Schedules, the primary one first. Workspace members see the Schedules they may read. nodeId names the Schedule node of the Flow that owns the Schedule; endsAt is its end date.

        ``GET /api/schedules`` · requires administrator.
        """
        return self.call("GET", "/api/schedules", query, None)

    def create_schedule(self, body: Any) -> Any:
        """Create a schedule.

        kind cron (five-field expression in an IANA timezone) or once (at runAt); missedPolicy skip or once. Give procedureId, flowId or actionId; Flows and Actions take args. primary makes it the item's primary Schedule. checkActionId runs first: false skips, a list (or {items, state}) starts one run per item with the item's fields as arguments, and its state comes back next time. errorHandlerId runs after a failed occurrence, recoveryHandlerId after the next success. A schedule lives in its target's workspace; names are unique per workspace. Workspace Developers and admins schedule the Flows and Actions they can edit, never Procedures; the Schedule runs as its owner.

        ``POST /api/schedules`` · requires administrator.
        Body schema: ``ScheduleInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/schedules", None, body)

    def update_schedule(self, id: str, body: Any) -> Any:
        """Update a schedule.

        Current version required. Saving resets the next-run cursor and makes you its owner. A Schedule a Flow's Schedule node owns changes only in the Flow (409).

        ``PUT /api/schedules/{id}`` · requires administrator.
        Body schema: ``ScheduleInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/schedules/{id}", {"id": id}), None, body)

    def delete_schedule(self, id: str, body: Any) -> Any:
        """Delete a schedule.

        Current version required. Moves it to its workspace's trash. A Schedule a Flow's Schedule node owns is removed with the node (409).

        ``DELETE /api/schedules/{id}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/schedules/{id}", {"id": id}), None, body)

    def list_workspaces(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List workspaces.

        Administrators see every workspace (role owner); others see the workspaces they are members of, with their role.

        ``GET /api/workspaces`` · requires any role.
        """
        return self.call("GET", "/api/workspaces", query, None)

    def read_every_workspace_s_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read every workspace's settings.

        Every workspace with its colour, trash retention, items, members and workspace admins; the defaults new workspaces start with; and whether the caller is a super administrator, who alone changes them.

        ``GET /api/instance/workspaces`` · requires administrator.
        """
        return self.call("GET", "/api/instance/workspaces", query, None)

    def change_settings_across_workspaces(self, body: Any) -> Any:
        """Change settings across workspaces.

        Super administrators. In every workspace listed (ids, 1–500), in one transaction: set color and trashDays (1–365) when given, add or re-role addMembers (people who are not administrators), and remove removeMembers (who also leave its groups and stop owning its folders). One audit record per workspace (instance.workspaces.change).

        ``PUT /api/instance/workspaces`` · requires administrator.
        Body schema: ``InstanceWorkspacesChange`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/instance/workspaces", None, body)

    def change_defaults_of_new_workspaces(self, body: Any) -> Any:
        """Change the defaults of new workspaces.

        Super administrators. The colour, trash retention and members (with their roles) a new workspace starts with, when its creator leaves them out. Current version required (0 before any were set; 409 otherwise). Audited.

        ``PUT /api/instance/workspace-defaults`` · requires administrator.
        Body schema: ``WorkspaceDefaults`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/instance/workspace-defaults", None, body)

    def create_workspace(self, body: Any) -> Any:
        """Create a workspace.

        Names are unique, 1–80 characters, without a slash. color is one of cyan, magenta, green, amber, blue, violet, red or gray. trashDays 1–365 (default 30).

        ``POST /api/workspaces`` · requires administrator.
        Body schema: ``WorkspaceInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/workspaces", None, body)

    def search_workspace_content(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Search workspace content.

        q (2–200 characters) matches names, descriptions, tags, folders, Action scripts and arguments, Procedure definitions and Schedule timing in the workspaces you can see. workspace narrows it to one ID; kind to action, procedure or schedule. Up to 200 items, five matches each, with line numbers in scripts.

        ``GET /api/workspaces/search`` · requires any role.
        """
        return self.call("GET", "/api/workspaces/search", query, None)

    def read_workspace(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a workspace.

        Members and administrators; others get 404.

        ``GET /api/workspaces/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}", {"id": id}), query, None)

    def update_workspace(self, id: str, body: Any) -> Any:
        """Update a workspace.

        Workspace administrators and administrators. Current version required.

        ``PUT /api/workspaces/{id}`` · requires any role.
        Body schema: ``WorkspaceInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/workspaces/{id}", {"id": id}), None, body)

    def delete_workspace(self, id: str, body: Any) -> Any:
        """Delete a workspace.

        Only empty workspaces; their folders, members, invitations and trash go with them. The default workspace stays.

        ``DELETE /api/workspaces/{id}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/workspaces/{id}", {"id": id}), None, body)

    def list_workspace_members(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List workspace members.

        Members and administrators. Pending invitations are listed for those who manage the workspace.

        ``GET /api/workspaces/{id}/members`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/members", {"id": id}), query, None)

    def change_member_s_role(self, id: str, user: str, body: Any) -> Any:
        """Change a member's role.

        Workspace administrators and administrators. role is admin (manages members, invitations, settings, folders and permissions, and every item), developer (creates, edits, tests, deploys and runs items), operator (runs items and reads their runs) or viewer (reads).

        ``PUT /api/workspaces/{id}/members/{user}`` · requires any role.
        Body schema: ``WorkspaceRole`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/workspaces/{id}/members/{user}", {"id": id, "user": user}), None, body)

    def remove_workspace_member(self, id: str, user: str) -> Any:
        """Remove a workspace member.

        Workspace administrators and administrators; members can remove themselves to leave.

        ``DELETE /api/workspaces/{id}/members/{user}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/workspaces/{id}/members/{user}", {"id": id, "user": user}), None, None)

    def invite_account_to_workspace(self, id: str, body: Any) -> Any:
        """Invite an account to a workspace.

        Workspace administrators and administrators. username is an existing active account's exact user name; administrators already have every workspace. Expires after 14 days; inviting again renews it.

        ``POST /api/workspaces/{id}/invitations`` · requires any role.
        Body schema: ``WorkspaceInvitationInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/invitations", {"id": id}), None, body)

    def revoke_workspace_invitation(self, id: str, invitation: str) -> Any:
        """Revoke a workspace invitation.

        Workspace administrators and administrators.

        ``DELETE /api/workspaces/{id}/invitations/{invitation}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/workspaces/{id}/invitations/{invitation}", {"id": id, "invitation": invitation}), None, None)

    def list_your_workspace_invitations(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List your workspace invitations.

        Pending, unexpired invitations for the signed-in account.

        ``GET /api/invitations`` · requires any role.
        """
        return self.call("GET", "/api/invitations", query, None)

    def accept_workspace_invitation(self, invitation: str) -> Any:
        """Accept a workspace invitation.

        Makes you a member with the invited role.

        ``POST /api/invitations/{invitation}/accept`` · requires any role.
        """
        return self.call("POST", self._path("/api/invitations/{invitation}/accept", {"invitation": invitation}), None, None)

    def decline_workspace_invitation(self, invitation: str) -> Any:
        """Decline a workspace invitation.

        ``POST /api/invitations/{invitation}/decline`` · requires any role.
        """
        return self.call("POST", self._path("/api/invitations/{invitation}/decline", {"invitation": invitation}), None, None)

    def list_folders(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List folders.

        Members and administrators. canManage reports whether you may change each folder.

        ``GET /api/workspaces/{id}/folders`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/folders", {"id": id}), query, None)

    def create_folder(self, id: str, body: Any) -> Any:
        """Create a folder.

        Workspace administrators and administrators. owners are member user IDs who manage the folder, edit its items and share it with the workspace administrators. restricted hides its items from members who are not workspace administrators, owners or named in its permissions.

        ``POST /api/workspaces/{id}/folders`` · requires any role.
        Body schema: ``WorkspaceFolderInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/folders", {"id": id}), None, body)

    def update_folder(self, id: str, folder: str, body: Any) -> Any:
        """Update a folder.

        Workspace administrators, administrators and the folder's owners. Current version required.

        ``PUT /api/workspaces/{id}/folders/{folder}`` · requires any role.
        Body schema: ``WorkspaceFolderInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/workspaces/{id}/folders/{folder}", {"id": id, "folder": folder}), None, body)

    def delete_folder(self, id: str, folder: str, body: Any) -> Any:
        """Delete a folder.

        Workspace administrators, administrators and the folder's owners; only empty folders.

        ``DELETE /api/workspaces/{id}/folders/{folder}`` · requires any role.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/workspaces/{id}/folders/{folder}", {"id": id, "folder": folder}), None, body)

    def list_workspace_items(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List workspace items.

        Members and administrators. Actions, Procedures and Schedules with folder, tags, modification time and last run. Filters: kind, folder (an ID or none), tag, q (names and descriptions).

        ``GET /api/workspaces/{id}/items`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/items", {"id": id}), query, None)

    def read_workspace_item(self, id: str, kind: str, item: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a workspace item.

        Members and administrators: the definition (an Action's script and default arguments, an Outline Flow's OpenFlow document or a Builder Flow's graph, a Procedure's stages, a Schedule's timing) and its latest 20 runs. Webhook secrets are never included.

        ``GET /api/workspaces/{id}/items/{kind}/{item}`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/items/{kind}/{item}", {"id": id, "kind": kind, "item": item}), query, None)

    def put_item_in_folder(self, id: str, kind: str, item: str, body: Any) -> Any:
        """Put an item in a folder.

        Workspace administrators, administrators and people who may edit the item. folderId null takes it out of its folder.

        ``PUT /api/workspaces/{id}/items/{kind}/{item}/folder`` · requires any role.
        Body schema: ``WorkspaceFolderAssignment`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/workspaces/{id}/items/{kind}/{item}/folder", {"id": id, "kind": kind, "item": item}), None, body)

    def read_workspace_s_error_handler(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a workspace's error handler.

        Workspace administrators and administrators. The Action that runs when an Action or Flow of the workspace fails, whether test runs count, the items left out, who set it and since when, and the last 20 failures it handled with the handler run each started (or why none started).

        ``GET /api/workspaces/{id}/error-handler`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/error-handler", {"id": id}), query, None)

    def set_workspace_s_error_handler(self, id: str, body: Any) -> Any:
        """Set a workspace's error handler.

        Administrators: the handler runs as whoever sets it. actionId must be an Action of the workspace; "" removes the handler. skip lists action:<id> and flow:<id> items whose failures are not handled. The handler gets workspace, workspaceId, kind, itemId, item, job, startedBy, startedAt, finishedAt and error (the end of the run's output). Each failed run (not Flow steps or Procedure stages, not the handler's own runs, not test runs unless includeTests) starts it once. Current version required (0 when none is set). Audited.

        ``PUT /api/workspaces/{id}/error-handler`` · requires administrator.
        Body schema: ``WorkspaceErrorHandlerInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/workspaces/{id}/error-handler", {"id": id}), None, body)

    def list_folder_and_item_permissions(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List folder and item permissions.

        Members. target limits it to one folder or item.

        ``GET /api/workspaces/{id}/permissions`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/permissions", {"id": id}), query, None)

    def share_folder_or_item(self, id: str, body: Any) -> Any:
        """Share a folder or item.

        Workspace administrators and the owners of the folder (or of the item's folder). principal is a member (user:<id>) or a workspace group (group:<id>); level read, run or write. Permissions raise a member's role on the folder's items or the item, and open restricted folders. Sharing again changes the level.

        ``POST /api/workspaces/{id}/permissions`` · requires any role.
        Body schema: ``WorkspacePermissionInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/permissions", {"id": id}), None, body)

    def remove_folder_or_item_permission(self, id: str, permission: str) -> Any:
        """Remove a folder or item permission.

        Workspace administrators and the folder's owners.

        ``DELETE /api/workspaces/{id}/permissions/{permission}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/workspaces/{id}/permissions/{permission}", {"id": id, "permission": permission}), None, None)

    def list_workspace_s_shared_values(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a workspace's shared values.

        Members. The shared variables and secrets the workspace's developers may bind in Actions, Flow steps and app tables; never their values.

        ``GET /api/workspaces/{id}/shared-values`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/shared-values", {"id": id}), query, None)

    def choose_workspace_s_shared_values(self, id: str, body: Any) -> Any:
        """Choose a workspace's shared values.

        Administrators acting with their own role. Replaces the list; version is the workspace's (409 when it changed).

        ``PUT /api/workspaces/{id}/shared-values`` · requires administrator.
        Body schema: ``WorkspaceSharedValuesInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/workspaces/{id}/shared-values", {"id": id}), None, body)

    def move_item_to_another_workspace(self, id: str, kind: str, item: str, body: Any) -> Any:
        """Move an item to another workspace.

        Leaves its folder behind. A Procedure takes its Schedules along; a Schedule moves with its Procedure (409). 409 when a name is taken in the destination.

        ``POST /api/workspaces/{id}/items/{kind}/{item}/move`` · requires administrator.
        Body schema: ``WorkspaceMove`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/items/{kind}/{item}/move", {"id": id, "kind": kind, "item": item}), None, body)

    def read_workspace_run(self, id: str, job: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a workspace run.

        Members and administrators: an execution of one of the workspace's Actions or Procedures, with its output.

        ``GET /api/workspaces/{id}/runs/{job}`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/runs/{job}", {"id": id, "job": job}), query, None)

    def list_trash(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List the trash.

        Members and administrators. Deleted items, newest first, with when each is removed for good.

        ``GET /api/workspaces/{id}/trash`` · requires any role.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/trash", {"id": id}), query, None)

    def restore_deleted_item(self, id: str, entry: str) -> Any:
        """Restore a deleted item.

        Restores it with its ID, tags and run history. A folder that no longer exists is dropped; Schedules come back disabled and need their Procedure (409). 409 when its name is taken.

        ``POST /api/workspaces/{id}/trash/{entry}/restore`` · requires administrator.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/trash/{entry}/restore", {"id": id, "entry": entry}), None, None)

    def delete_item_for_good(self, id: str, entry: str) -> Any:
        """Delete an item for good.

        Also removes its tags.

        ``DELETE /api/workspaces/{id}/trash/{entry}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/workspaces/{id}/trash/{entry}", {"id": id, "entry": entry}), None, None)

    def preview_schedule_occurrences(self, body: Any) -> Any:
        """Preview schedule occurrences.

        Returns the next five occurrences.

        ``POST /api/schedules/preview`` · requires administrator.
        Body schema: ``SchedulePreview`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/schedules/preview", None, body)

    def read_schedule_history(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read schedule history.

        Latest 100 recorded occurrences.

        ``GET /api/schedules/{id}/history`` · requires administrator.
        """
        return self.call("GET", self._path("/api/schedules/{id}/history", {"id": id}), query, None)

    def list_executions(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List executions.

        Newest first, 50 per page; nextCursor=0 ends pagination.

        ``GET /api/jobs`` · requires administrator.
        """
        return self.call("GET", "/api/jobs", query, None)

    def read_execution_and_output(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an execution and output.

        Output is bounded and may contain workload secrets.

        ``GET /api/jobs/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/jobs/{id}", {"id": id}), query, None)

    def cancel_execution(self, id: str) -> Any:
        """Cancel an execution.

        Running work receives a cancellation request; terminal jobs return 409.

        ``POST /api/jobs/{id}/cancel`` · requires administrator.
        """
        return self.call("POST", self._path("/api/jobs/{id}/cancel", {"id": id}), None, None)

    def read_telemetry_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read telemetry settings.

        Whether anonymous telemetry is on (off by default), the collector, when it last sent and the last report.

        ``GET /api/telemetry`` · requires administrator.
        """
        return self.call("GET", "/api/telemetry", query, None)

    def turn_telemetry_on_or_off(self, body: Any) -> Any:
        """Turn telemetry on or off.

        collector must be https. Turning it on makes a random installation ID; turning it off forgets it. Current version required.

        ``PUT /api/telemetry`` · requires administrator.
        Body schema: ``TelemetryInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/telemetry", None, body)

    def preview_telemetry_report(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Preview the telemetry report.

        Exactly what would be sent: the installation ID, version, OS, architecture, database major version, bucketed counts, agent platforms and features in use.

        ``GET /api/telemetry/preview`` · requires administrator.
        """
        return self.call("GET", "/api/telemetry/preview", query, None)

    def send_telemetry_report_now(self) -> Any:
        """Send a telemetry report now.

        Does nothing while telemetry is off; 502 with why when the collector refuses it.

        ``POST /api/telemetry/send`` · requires administrator.
        """
        return self.call("POST", "/api/telemetry/send", None, None)

    def read_open_telemetry_export_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read OpenTelemetry export settings.

        Whether traces and service logs go to an OpenTelemetry collector (off by default), its OTLP/HTTP endpoint, the names of the headers sent to it (values are never shown), the service name, the sample ratio, and this Core's exported and dropped spans and log records with the last export and error.

        ``GET /api/opentelemetry`` · requires administrator.
        """
        return self.call("GET", "/api/opentelemetry", query, None)

    def change_open_telemetry_export(self, body: Any) -> Any:
        """Change OpenTelemetry export.

        endpoint is the collector's OTLP/HTTP base address (traces to /v1/traces, logs to /v1/logs, JSON encoding). headers (up to 20) are sealed; an empty value keeps the stored one, and leaving a header out removes it. sampleRatio 0–1 applies to traces Core starts; traces with a sampled traceparent follow their caller. Current version required (409). Audited.

        ``PUT /api/opentelemetry`` · requires administrator.
        Body schema: ``OpenTelemetryInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/opentelemetry", None, body)

    def send_test_trace_and_log(self) -> Any:
        """Send a test trace and log.

        Sends a span and a log record now, whatever the sample ratio; 502 with the collector's answer when it refuses, 409 while export is off.

        ``POST /api/opentelemetry/test`` · requires administrator.
        """
        return self.call("POST", "/api/opentelemetry/test", None, None)

    def read_prometheus_metrics_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Prometheus metrics settings.

        Whether GET /metrics answers (off by default), whether a scrape token was issued and when, whether scrapes from this machine need no token, the networks scrapes may come from, and this Core's last scrape.

        ``GET /api/metrics/settings`` · requires administrator.
        """
        return self.call("GET", "/api/metrics/settings", query, None)

    def change_prometheus_metrics_settings(self, body: Any) -> Any:
        """Change Prometheus metrics settings.

        Turning metrics on needs a scrape token or loopback scrapes. networks are CIDR ranges or addresses (at most 32); when set, scrapes from elsewhere are refused even with the token. Current version required (409 otherwise). Audited.

        ``PUT /api/metrics/settings`` · requires administrator.
        Body schema: ``MetricsSettingsInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/metrics/settings", None, body)

    def issue_scrape_token(self) -> Any:
        """Issue a scrape token.

        Returns a new wmm_ token once, replacing any earlier one; scrapers send it as Authorization: Bearer. Only its SHA-256 digest is stored. Audited.

        ``POST /api/metrics/token`` · requires administrator.
        """
        return self.call("POST", "/api/metrics/token", None, None)

    def revoke_scrape_token(self) -> Any:
        """Revoke the scrape token.

        Scrapes with the token stop; metrics turn off unless scrapes from this machine are allowed. Audited.

        ``DELETE /api/metrics/token`` · requires administrator.
        """
        return self.call("DELETE", "/api/metrics/token", None, None)

    def preview_metrics(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Preview the metrics.

        Exactly what GET /metrics returns now, in the Prometheus text format.

        ``GET /api/metrics/preview`` · requires administrator.
        """
        return self.call("GET", "/api/metrics/preview", query, None)

    def export_instance_configuration(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Export the instance configuration.

        The instance and worker configuration as a YAML document (apiVersion wemanageit.io/v1, kind Instance): general, executions, serviceLogs and monitoring settings, and every worker group. Secrets and tokens are never in it. format=yaml returns the YAML itself instead of {document}.

        ``GET /api/instance/config`` · requires administrator.
        """
        return self.call("GET", "/api/instance/config", query, None)

    def plan_instance_configuration(self, body: Any) -> Any:
        """Plan an instance configuration.

        What applying document would change, field by field, without changing anything. Sections left out are not managed; listed worker groups are created or updated, others kept, or deleted with prune. 400 with problems for an invalid document (unknown sections or fields, wrong apiVersion or kind, unnamed or repeated groups).

        ``POST /api/instance/config/plan`` · requires administrator.
        Body schema: ``InstanceConfigInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/instance/config/plan", None, body)

    def apply_instance_configuration(self, body: Any) -> Any:
        """Apply an instance configuration.

        Makes the planned changes through the same operations as the UI (validated and audited each), settings first, then worker groups created, updated and (with prune) deleted. 422 with each refused change's error when any failed; the others still apply. Audited as instance.config.apply.

        ``POST /api/instance/config/apply`` · requires administrator.
        Body schema: ``InstanceConfigInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/instance/config/apply", None, body)

    def read_versions(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read versions.

        Core's version, the newest release from the release feed (update available, current or unknown for development builds and before a check), and each agent's reported version and platform (current, behind, ahead or unknown). coreUpgrade.valkey, when set, says that upgrading Core also adds a Valkey container (Core requires one) and where; Core installs where the upgrade cannot add one (Swarm, Kubernetes, host networking) are not eligible. valkeyNotice is set after an in-app upgrade added Valkey to a Compose install whose file does not have the valkey service yet: container, the Compose file (file) and the service to add (service).

        ``GET /api/versions`` · requires administrator.
        """
        return self.call("GET", "/api/versions", query, None)

    def save_release_feed(self, body: Any) -> Any:
        """Save the release feed.

        feed is an https latest-release API in GitLab's or GitHub's format; autoCheck checks it daily. token (write-only, sealed) is sent to the feed as a bearer token, for a private project; clearToken removes it, and moving the feed to another host without a new token forgets it. Current version required.

        ``PUT /api/versions/settings`` · requires administrator.
        Body schema: ``VersionSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/versions/settings", None, body)

    def check_for_new_release(self) -> Any:
        """Check for a new release.

        Asks the release feed once, sending nothing about this installation but its access token when one is set. A feed that fails is recorded: 200 with latest.error saying what came back (HTTP status, not JSON, empty, redirected). 400 when no feed is set.

        ``POST /api/versions/check`` · requires administrator.
        """
        return self.call("POST", "/api/versions/check", None, None)

    def read_release_for_we_manage_it_desktop(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the release for WeManageIt Desktop.

        The newest release Core knows of from its release feed, with that release's signed manifest (base64) and signature when they verify with Core's release key; both empty before a check, when the release is not signed, or when Core has no release key. WeManageIt Desktop checks the signature again with the key it carries and installs only a file whose SHA-256 the manifest names.

        ``GET /api/desktop/release`` · requires any role.
        """
        return self.call("GET", "/api/desktop/release", query, None)

    def upgrade_core_in_place(self, body: Any) -> Any:
        """Upgrade Core in place.

        When a newer release is known and Core runs in a container on the :latest (or untagged) image with the Docker socket mounted (409 with why otherwise, or while another upgrade runs). Backs up the database first when backup is set, pulls the image with the Registries credentials that apply everywhere, and starts a helper container from it that replaces Core, waits until it is healthy, and restores the previous container when it is not. Poll the upgrade, then /readyz, until the new version answers. Audited.

        ``POST /api/versions/upgrade/core`` · requires administrator.
        Body schema: ``VersionUpgradeCore`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/versions/upgrade/core", None, body)

    def upgrade_agents_in_place(self, body: Any) -> Any:
        """Upgrade agents in place.

        Agents on the :latest image, and agents that run as the systemd service (upgrade.method native), one at a time, through each agent: pulls the image on its server and starts a helper that replaces the agent, or sends the binary the signed release names, which the agent checks against the release key it carries and swaps with a helper that rolls back if the new agent does not reach Core within 5 minutes; then waits for it to reconnect with the new version, and stops at the first that does not upgrade (rolled-back when the previous version runs again). 409 while Core is older than the newest release, for an agent that cannot be upgraded here (with why), or while another upgrade runs. Audited.

        ``POST /api/versions/upgrade/agents`` · requires administrator.
        Body schema: ``VersionUpgradeAgents`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/versions/upgrade/agents", None, body)

    def read_upgrade(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an upgrade.

        Its status (running, succeeded, failed, rolled-back or skipped), stage (queued, backup, pull, restart, reconnect, done) and log.

        ``GET /api/versions/upgrades/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/versions/upgrades/{id}", {"id": id}), query, None)

    def read_jobs_dispatcher_s_status(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the jobs dispatcher's status.

        Whether this Core leads the dispatcher and is starting executions: state (starting, running, standby, failing or stopped), the session holding its lock in standby, restarts, running executions, stopped handlers that have not returned, and running executions found with nothing running them; ok, problem and action say what is wrong and what to do.

        ``GET /api/jobs/health`` · requires administrator.
        """
        return self.call("GET", "/api/jobs/health", query, None)

    def summarize_execution_queue(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Summarize the execution queue.

        Running and pending counts, shared slot use, the last 24 hours (outcomes, success rate, 95th percentile duration), unresolved failures, the dispatcher's status (as GET /api/jobs/health), why each of the first 25 pending executions in line waits, and the kinds, people and tags of the last 30 days.

        ``GET /api/jobs/summary`` · requires administrator.
        """
        return self.call("GET", "/api/jobs/summary", query, None)

    def read_execution_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read execution settings.

        ``GET /api/jobs/settings`` · requires administrator.
        """
        return self.call("GET", "/api/jobs/settings", query, None)

    def prune_run_history_now(self) -> Any:
        """Prune run history now.

        Deletes finished runs past their retention periods, as the hourly pruning does, and returns how many.

        ``POST /api/jobs/prune`` · requires administrator.
        """
        return self.call("POST", "/api/jobs/prune", None, None)

    def save_execution_settings(self, body: Any) -> Any:
        """Save execution settings.

        concurrency 1–32; timeoutMinutes 1–1440; retentionDays keeps runs that succeeded without interruption and problemRetentionDays keeps failed, cancelled and interrupted runs, 0–3650 days each (0 keeps them forever; problemRetentionDays unset follows retentionDays); coreTags are the worker tags Core itself runs. Pausing prevents new dispatch.

        ``PUT /api/jobs/settings`` · requires administrator.
        Body schema: ``JobSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/jobs/settings", None, body)

    def read_execution_details(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read execution details.

        Inputs with secret arguments shown as [secret], and the structured result, of Action runs.

        ``GET /api/jobs/{id}/details`` · requires administrator.
        """
        return self.call("GET", self._path("/api/jobs/{id}/details", {"id": id}), query, None)

    def mark_failed_run_resolved(self, id: str, body: Any) -> Any:
        """Mark a failed run resolved.

        Only failed or cancelled runs; resolved=false reopens it. The run's outcome is unchanged.

        ``POST /api/jobs/{id}/resolve`` · requires administrator.
        Body schema: ``JobResolve`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/jobs/{id}/resolve", {"id": id}), None, body)

    def list_run_s_public_links(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a run's public links.

        Active links only; the tokens are never shown again.

        ``GET /api/jobs/{id}/links`` · requires administrator.
        """
        return self.call("GET", self._path("/api/jobs/{id}/links", {"id": id}), query, None)

    def share_run_with_public_link(self, id: str, body: Any) -> Any:
        """Share a run with a public link.

        hours 1–720 (24 by default). Refused when the run's workspace restricts public links, unless you bypass its rules.

        ``POST /api/jobs/{id}/links`` · requires administrator.
        Body schema: ``RunLinkInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/jobs/{id}/links", {"id": id}), None, body)

    def revoke_run_s_public_links(self, id: str) -> Any:
        """Revoke a run's public links.

        ``DELETE /api/jobs/{id}/links`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/jobs/{id}/links", {"id": id}), None, None)

    def cancel_flow_run_s_automatic_retry(self, job: str) -> Any:
        """Cancel a Flow run's automatic retry.

        Cancels the retry a failed run is waiting for, and so the retries after it; 409 when none is waiting.

        ``POST /api/flow-runs/{job}/cancel-retry`` · requires administrator.
        """
        return self.call("POST", self._path("/api/flow-runs/{job}/cancel-retry", {"job": job}), None, None)

    def restart_flow_run_from_step(self, job: str, body: Any) -> Any:
        """Restart a Flow run from a step.

        from is a top-level step (a node, in a graph run); the steps before it keep their results, and in a graph run every node not downstream of it. latest runs the Flow's saved version.

        ``POST /api/flow-runs/{job}/restart`` · requires administrator.
        Body schema: ``FlowRestart`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/flow-runs/{job}/restart", {"job": job}), None, body)

    def read_service_logs(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read service logs.

        Core's and workers' log lines, newest first, 200 per page. Filter by source, level, q (text), from and to (RFC 3339); before pages by id.

        ``GET /api/service-logs`` · requires administrator.
        """
        return self.call("GET", "/api/service-logs", query, None)

    def list_service_log_sources(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List service log sources.

        core and one per worker.

        ``GET /api/service-logs/sources`` · requires administrator.
        """
        return self.call("GET", "/api/service-logs/sources", query, None)

    def read_service_log_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read service log settings.

        ``GET /api/service-logs/settings`` · requires administrator.
        """
        return self.call("GET", "/api/service-logs/settings", query, None)

    def save_service_log_settings(self, body: Any) -> Any:
        """Save service log settings.

        retentionDays 1–365.

        ``PUT /api/service-logs/settings`` · requires administrator.
        Body schema: ``ServiceLogSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/service-logs/settings", None, body)

    def read_service_log_archive(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the service log archive.

        Where service logs are archived (S3-compatible storage), whether a secret key is stored (never shown), the end of the last archived hour, the last run, objects written and the last error.

        ``GET /api/service-logs/archive`` · requires administrator.
        """
        return self.call("GET", "/api/service-logs/archive", query, None)

    def change_service_log_archive(self, body: Any) -> Any:
        """Change the service log archive.

        Turning it on writes and deletes a probe object first; 400 with the storage's answer when it refuses. An empty secretKey keeps the stored one (sealed); clearSecret removes it. Archiving starts from the oldest line kept. Current version required (409). Audited.

        ``PUT /api/service-logs/archive`` · requires administrator.
        Body schema: ``ServiceLogArchiveInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/service-logs/archive", None, body)

    def archive_service_logs_now(self) -> Any:
        """Archive service logs now.

        Writes every complete hour not archived yet (up to 48) as <prefix>/service-logs/YYYY/MM/DD/HH.jsonl.gz (UTC, gzip-compressed JSON lines of at, source, level and message). Core also does this every ten minutes. 502 when the storage refuses.

        ``POST /api/service-logs/archive/run`` · requires administrator.
        """
        return self.call("POST", "/api/service-logs/archive/run", None, None)

    def list_worker_groups(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List worker groups.

        With their workers, and the pending and running work for their tags.

        ``GET /api/worker-groups`` · requires administrator.
        """
        return self.call("GET", "/api/worker-groups", query, None)

    def create_worker_group(self, body: Any) -> Any:
        """Create a worker group.

        Tags route Actions and Flow steps to its workers; dedicated limits it to one Action.

        ``POST /api/worker-groups`` · requires administrator.
        Body schema: ``WorkerGroup`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/worker-groups", None, body)

    def update_worker_group(self, name: str, body: Any) -> Any:
        """Update a worker group.

        Current version required.

        ``PUT /api/worker-groups/{name}`` · requires administrator.
        Body schema: ``WorkerGroup`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/worker-groups/{name}", {"name": name}), None, body)

    def delete_worker_group(self, name: str, body: Any) -> Any:
        """Delete a worker group.

        Its workers stop being able to claim work.

        ``DELETE /api/worker-groups/{name}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/worker-groups/{name}", {"name": name}), None, body)

    def issue_worker_group_token(self, name: str) -> Any:
        """Issue a worker group token.

        Shown once; replaces the previous token.

        ``POST /api/worker-groups/{name}/token`` · requires administrator.
        """
        return self.call("POST", self._path("/api/worker-groups/{name}/token", {"name": name}), None, None)

    def read_worker_group_s_events(self, name: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a worker group's events.

        Starts, losses, scaling and script results, newest first.

        ``GET /api/worker-groups/{name}/events`` · requires administrator.
        """
        return self.call("GET", self._path("/api/worker-groups/{name}/events", {"name": name}), query, None)

    def read_execution_queue(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the execution queue.

        Every pool (Core and each worker group): executions it could start now, how long the oldest has waited, how many it runs and its slots, live and lost workers; executions waiting per tag; tags no pool runs (unserved); and start delays over the last hour (p50, p95 and max seconds, on Core and on workers).

        ``GET /api/queue`` · requires administrator.
        """
        return self.call("GET", "/api/queue", query, None)

    def read_queue_and_concurrency_history(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read queue and concurrency history.

        range=1h, 6h, 24h (default), 7d or 30d. Per pool: pending and slots averaged, running at its peak, and the oldest wait per bucket (1, 2, 5, 30 or 120 minutes), from samples kept 30 days; start delay percentiles per bucket, on Core and on workers.

        ``GET /api/queue/history`` · requires administrator.
        """
        return self.call("GET", "/api/queue/history", query, None)

    def list_event_triggers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List event triggers.

        workspace limits the list. Each shows its status, last error and event count.

        ``GET /api/triggers`` · requires administrator.
        """
        return self.call("GET", "/api/triggers", query, None)

    def create_event_trigger(self, body: Any) -> Any:
        """Create an event trigger.

        Kinds: email (smtp or imap), websocket, postgres, mqtt, kafka, nats, amqp, sqs, pubsub, eventgrid, nextcloud, gdrive, gcalendar, plugin (config plugin, event and optionally connection: an installed API 4 plugin event). See docs/TRIGGERS.md for each kind's config.

        ``POST /api/triggers`` · requires administrator.
        Body schema: ``TriggerInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/triggers", None, body)

    def read_event_trigger(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an event trigger.

        SMTP triggers show their address and Event Grid triggers their endpoint, each with its token.

        ``GET /api/triggers/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/triggers/{id}", {"id": id}), query, None)

    def update_event_trigger(self, id: str, body: Any) -> Any:
        """Update an event trigger.

        Current version required. A changed source starts over from its newest events.

        ``PUT /api/triggers/{id}`` · requires administrator.
        Body schema: ``TriggerInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/triggers/{id}", {"id": id}), None, body)

    def rotate_event_trigger_s_token(self, id: str) -> Any:
        """Rotate an event trigger's token.

        Event Grid and SMTP email triggers only. Returns the trigger with its new endpoint or address; the old token stops working at once.

        ``POST /api/triggers/{id}/token`` · requires administrator.
        """
        return self.call("POST", self._path("/api/triggers/{id}/token", {"id": id}), None, None)

    def delete_event_trigger(self, id: str, body: Any) -> Any:
        """Delete an event trigger.

        PostgreSQL triggers also drop their replication slot.

        ``DELETE /api/triggers/{id}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/triggers/{id}", {"id": id}), None, body)

    def list_item_versions(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List item versions.

        Filter by workspace, kind (action, flow, app, route, schedule, trigger, variable), id or name. Newest first.

        ``GET /api/item-versions`` · requires administrator.
        """
        return self.call("GET", "/api/item-versions", query, None)

    def read_item_version(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an item version.

        With its definition; secret variable values are never shown.

        ``GET /api/item-versions/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/item-versions/{id}", {"id": id}), query, None)

    def compare_item_version(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Compare an item version.

        against=previous (default), current, or another version's ID of the same item.

        ``GET /api/item-versions/{id}/diff`` · requires administrator.
        """
        return self.call("GET", self._path("/api/item-versions/{id}/diff", {"id": id}), query, None)

    def redeploy_item_version(self, id: str, body: Any) -> Any:
        """Redeploy an item version.

        Deploys it as a new version, under the workspace's protection rules.

        ``POST /api/item-versions/{id}/redeploy`` · requires administrator.
        Body schema: ``Message`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/item-versions/{id}/redeploy", {"id": id}), None, body)

    def read_workspace_s_delivery_settings(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a workspace's delivery settings.

        Pairing, protection rules, path prefix and Git sync (with its webhook).

        ``GET /api/workspaces/{id}/delivery`` · requires administrator.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/delivery", {"id": id}), query, None)

    def save_workspace_s_delivery_settings(self, id: str, body: Any) -> Any:
        """Save a workspace's delivery settings.

        Current version required. When protected, only its bypass users and groups change it.

        ``PUT /api/workspaces/{id}/delivery`` · requires administrator.
        Body schema: ``DeliveryRules`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/workspaces/{id}/delivery", {"id": id}), None, body)

    def export_workspace_s_definitions(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Export a workspace's definitions.

        format=files returns the file format ({path: content}); kinds limits it.

        ``GET /api/workspaces/{id}/definitions`` · requires administrator.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/definitions", {"id": id}), query, None)

    def import_definitions_into_workspace(self, id: str, body: Any) -> Any:
        """Import definitions into a workspace.

        A bundle or files. dryRun only plans; prune deletes what they lack. Protected workspaces take it only from bypass users.

        ``POST /api/workspaces/{id}/definitions`` · requires administrator.
        Body schema: ``DefinitionImport`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/definitions", {"id": id}), None, body)

    def commit_workspace_to_git_now(self, id: str) -> Any:
        """Commit a workspace to Git now.

        Needs Git push on.

        ``POST /api/workspaces/{id}/git/push`` · requires administrator.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/git/push", {"id": id}), None, None)

    def deploy_workspace_from_git_now(self, id: str) -> Any:
        """Deploy a workspace from Git now.

        Even when the commit is unchanged. 207 when some items failed.

        ``POST /api/workspaces/{id}/git/pull`` · requires administrator.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/git/pull", {"id": id}), None, None)

    def preview_git_pull(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Preview a Git pull.

        ``GET /api/workspaces/{id}/git/plan`` · requires administrator.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/git/plan", {"id": id}), query, None)

    def rotate_workspace_git_webhook_secret(self, id: str) -> Any:
        """Rotate the workspace Git webhook secret.

        Returns {secret, path, webhook} once; the old secret stops working at once. 404 until delivery settings are saved.

        ``POST /api/workspaces/{id}/git/secret`` · requires administrator.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/git/secret", {"id": id}), None, None)

    def fork_workspace(self, id: str, body: Any) -> Any:
        """Fork a workspace.

        Copies its items; Routes, Schedules and Triggers start disabled and paths carry the fork's prefix. Refused when the workspace restricts forks.

        ``POST /api/workspaces/{id}/fork`` · requires administrator.
        Body schema: ``ForkInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/fork", {"id": id}), None, body)

    def compare_fork_with_its_parent(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Compare a fork with its parent.

        How each item changed in the fork and in the parent since forking, with conflicts.

        ``GET /api/workspaces/{id}/fork`` · requires administrator.
        """
        return self.call("GET", self._path("/api/workspaces/{id}/fork", {"id": id}), query, None)

    def update_fork_from_its_parent(self, id: str) -> Any:
        """Update a fork from its parent.

        Takes the parent's changes the fork did not make; conflicts are listed for you to resolve.

        ``POST /api/workspaces/{id}/fork/update`` · requires administrator.
        """
        return self.call("POST", self._path("/api/workspaces/{id}/fork/update", {"id": id}), None, None)

    def list_remote_instances(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List remote instances.

        ``GET /api/remote-instances`` · requires administrator.
        """
        return self.call("GET", "/api/remote-instances", query, None)

    def add_remote_instance(self, body: Any) -> Any:
        """Add a remote instance.

        With an administrator's API key there, checked before saving.

        ``POST /api/remote-instances`` · requires administrator.
        Body schema: ``RemoteInstance`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/remote-instances", None, body)

    def remove_remote_instance(self, id: str) -> Any:
        """Remove a remote instance.

        ``DELETE /api/remote-instances/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/remote-instances/{id}", {"id": id}), None, None)

    def list_remote_instance_s_workspaces(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a remote instance's workspaces.

        ``GET /api/remote-instances/{id}/workspaces`` · requires administrator.
        """
        return self.call("GET", self._path("/api/remote-instances/{id}/workspaces", {"id": id}), query, None)

    def preview_promotion(self, body: Any) -> Any:
        """Preview a promotion.

        What would change in the target, with the items' dependencies, tests and gates.

        ``POST /api/promotions/preview`` · requires administrator.
        Body schema: ``PromotionInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/promotions/preview", None, body)

    def list_promotions(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List promotions.

        workspace (source or target) and status filter it.

        ``GET /api/promotions`` · requires administrator.
        """
        return self.call("GET", "/api/promotions", query, None)

    def request_promotion(self, body: Any) -> Any:
        """Request a promotion.

        Snapshots the items and the target's state for review.

        ``POST /api/promotions`` · requires administrator.
        Body schema: ``PromotionInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/promotions", None, body)

    def read_promotion(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a promotion.

        Changes against the target now, drift since the request, tests and what still blocks it.

        ``GET /api/promotions/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/promotions/{id}", {"id": id}), query, None)

    def review_promotion(self, id: str, body: Any) -> Any:
        """Review a promotion.

        Someone other than the requester.

        ``POST /api/promotions/{id}/review`` · requires administrator.
        Body schema: ``PromotionReview`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/promotions/{id}/review", {"id": id}), None, body)

    def refresh_promotion(self, id: str) -> Any:
        """Refresh a promotion.

        Takes the current source and target; reviews start over.

        ``POST /api/promotions/{id}/refresh`` · requires administrator.
        """
        return self.call("POST", self._path("/api/promotions/{id}/refresh", {"id": id}), None, None)

    def apply_promotion(self, id: str) -> Any:
        """Apply a promotion.

        Once approved, tested and without drift (bypass users skip approvals and tests). Runs as the chosen identity.

        ``POST /api/promotions/{id}/apply`` · requires administrator.
        """
        return self.call("POST", self._path("/api/promotions/{id}/apply", {"id": id}), None, None)

    def close_promotion(self, id: str) -> Any:
        """Close a promotion.

        ``POST /api/promotions/{id}/close`` · requires administrator.
        """
        return self.call("POST", self._path("/api/promotions/{id}/close", {"id": id}), None, None)

    def list_c_i_tests(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List CI tests.

        Test Actions and the items they test; a // wmi:test kind/name comment in a test Action adds it.

        ``GET /api/ci-tests`` · requires administrator.
        """
        return self.call("GET", "/api/ci-tests", query, None)

    def associate_c_i_test(self, body: Any) -> Any:
        """Associate a CI test.

        ``PUT /api/ci-tests`` · requires administrator.
        Body schema: ``CITest`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/ci-tests", None, body)

    def remove_c_i_test(self, body: Any) -> Any:
        """Remove a CI test.

        ``DELETE /api/ci-tests`` · requires administrator.
        Body schema: ``CITest`` in the OpenAPI contract.
        """
        return self.call("DELETE", "/api/ci-tests", None, body)

    def read_c_i_results(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read CI results.

        The latest run of each test, by workspace, kind and name.

        ``GET /api/ci-results`` · requires administrator.
        """
        return self.call("GET", "/api/ci-results", query, None)

    def model_context_protocol(self, body: Any) -> Any:
        """Model Context Protocol.

        JSON-RPC 2.0 (MCP 2025-06-18): run deployed Actions and Flows as tools, and list, read, validate, save and delete items. workspace limits the tools. Workspace members get a run tool for each Flow they may run, get_run and list_workspaces.

        ``POST /api/mcp`` · requires administrator.
        Body schema: ``MCPMessage`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/mcp", None, body)

    def m_c_p_server_stream(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """MCP server stream.

        Not offered: the server answers each POST.

        ``GET /api/mcp`` · requires administrator.
        """
        return self.call("GET", "/api/mcp", query, None)

    def read_workspace_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read workspace settings.

        ``GET /api/settings`` · requires any role.
        """
        return self.call("GET", "/api/settings", query, None)

    def read_date_and_time_defaults(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the date and time defaults.

        The instance default each person's own date and time settings fall back to. Each field is auto (the browser's) or a choice.

        ``GET /api/settings/datetime`` · requires any role.
        """
        return self.call("GET", "/api/settings/datetime", query, None)

    def save_date_and_time_defaults(self, body: Any) -> Any:
        """Save the date and time defaults.

        timeZone (auto or an IANA zone), dateFormat (auto, ymd, dmy, mdy or dmony), clock (auto, 12 or 24) and weekStart (auto, monday, sunday or saturday); empty fields are auto. Applies to emails, digests and reports for people without their own choice, and to pages they open. Display only: nothing runs at a different time. Audited.

        ``PUT /api/settings/datetime`` · requires administrator.
        Body schema: ``DateTimePrefs`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/settings/datetime", None, body)

    def read_section_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the section settings.

        Every Always Shown and Always Hidden section setting for the instance, groups (scopeName is the group) and people (scopeName is the username). Sections not listed are the person's choice.

        ``GET /api/sections/policies`` · requires administrator.
        """
        return self.call("GET", "/api/sections/policies", query, None)

    def set_sections_for_instance_group_or_person(self, body: Any) -> Any:
        """Set sections for the instance, a group or a person.

        scope instance, group or user, scopeId the group or person, and modes: section name to shown (Always Shown), hidden (Always Hidden) or choice (User's Choice). A person's setting beats their groups', which beat the instance's; when groups disagree, Always Shown wins. A workspace Always Hidden hides its pages; a page Always Shown keeps its workspace. Not a permission. Audited (settings.sections).

        ``PUT /api/sections/policies`` · requires administrator.
        Body schema: ``SectionPolicyInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/sections/policies", None, body)

    def read_person_s_sections(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a person's sections.

        What decides the person's view, as GET /api/me/sections returns it for them.

        ``GET /api/sections/people/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/sections/people/{id}", {"id": id}), query, None)

    def list_core_s_replicas(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Core's replicas.

        The Cores sharing this database, active first: each one's ID, the URL the others reach it on, role (active or standby), version, start time and last heartbeat (every 5 seconds; stale after 20). current is the Core that answered, which is the active one, since standbys forward requests to it. Without WMI_HA=on, the one Core is listed as active. See docs/HIGH-AVAILABILITY.md.

        ``GET /api/instance/replicas`` · requires administrator.
        """
        return self.call("GET", "/api/instance/replicas", query, None)

    def read_core_s_h_t_t_p_s_certificate(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read Core's HTTPS certificate.

        Whether Core serves HTTPS (the default; TLS=off serves plain HTTP behind a proxy), where its certificate comes from (files, custom, generated or none), the certificate and the local certificate authority, with warnings such as expiry within 14 days or hostnames it does not cover. Private keys are never returned.

        ``GET /api/tls`` · requires administrator.
        """
        return self.call("GET", "/api/tls", query, None)

    def upload_certificate(self, body: Any) -> Any:
        """Upload a certificate.

        PEM certificate (server certificate first, then intermediates in order) and its unencrypted PEM key: RSA of at least 2048 bits, ECDSA or Ed25519. Expired or not yet valid certificates are refused. Served to new connections at once. 409 when the version is stale or Core reads certificate files. Audited.

        ``PUT /api/tls/certificate`` · requires administrator.
        Body schema: ``TLSUpload`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/tls/certificate", None, body)

    def generate_certificate(self, body: Any) -> Any:
        """Generate a certificate.

        Issues a certificate for hostnames (1–20 DNS names, wildcards or IP addresses) valid for days (1–825, default 365) from the local certificate authority, created on first use and kept, so devices that trust it keep trusting new certificates. Generated certificates renew themselves 30 days before expiry. 409 when the version is stale or Core reads certificate files. Audited.

        ``POST /api/tls/generate`` · requires administrator.
        Body schema: ``TLSGenerate`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/tls/generate", None, body)

    def download_local_certificate_authority(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Download the local certificate authority.

        The CA certificate (application/x-pem-file) to trust on devices. 404 before one exists.

        ``GET /api/tls/authority`` · requires any role.
        """
        return self.call("GET", "/api/tls/authority", query, None)

    def rotate_local_certificate_authority(self, body: Any) -> Any:
        """Rotate the local certificate authority.

        stage creates a new authority, name-constrained to Core's names, registered internal names and private names, and trusts it next to the current one (the authority download and agents carry both; agents pick it up within a day). activate issues the served certificate from it and drops the old authority. cancel discards a staged authority. 409 when the version is stale or Core reads certificate files; 400 for an unknown action, staging twice or activating with nothing staged. Audited.

        ``POST /api/tls/authority/rotate`` · requires administrator.
        Body schema: ``TLSRotate`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/tls/authority/rotate", None, body)

    def set_automatic_certificates(self, body: Any) -> Any:
        """Set automatic certificates.

        Turns certificates from Let's Encrypt (or the ACME directory in TLS_ACME_DIRECTORY) on or off for 1–10 public DNS names. Turning them on needs acceptTerms. Core asks for them in the background, answers the authority's challenges on its HTTPS port (tls-alpn-01) and plain HTTP (http-01), keeps serving its current certificate until one arrives, and retries failures after an hour, doubling to a day. 409 when the version is stale or TLS_ACME_DOMAINS sets them. Audited.

        ``PUT /api/tls/acme`` · requires administrator.
        Body schema: ``TLSACME`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/tls/acme", None, body)

    def read_encryption_status(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the encryption status.

        How each network path of this installation is protected: browsers and clients to Core (HTTPS, certificate trust, HSTS, plain HTTP redirected or forwarded by a proxy), agents and workers (mutual TLS, TLS, through a proxy or plain), Core to PostgreSQL (socket, TLS verified or not, plain), callbacks and the public URL, and outbound destinations (audit forwarding, alert destinations, plugin connections). Each check has a state (encrypted, local, warning or plain), what protects it and, when it is not encrypted, the fix; counts per state. The overview's attention queue lists plain paths.

        ``GET /api/security/encryption`` · requires administrator.
        """
        return self.call("GET", "/api/security/encryption", query, None)

    def save_workspace_settings(self, body: Any) -> Any:
        """Save workspace settings.

        refreshSeconds 5–300. logsRole and inspectRole (viewer, operator or admin) choose who reads logs and inspections; maskEnvironment stops administrators from revealing environment values. quickAccessLimit 10–1000 is the most Quick Access entries one person may keep; 0 or absent is 100.

        ``PUT /api/settings`` · requires administrator.
        Body schema: ``Settings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/settings", None, body)

    def list_database_backups(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List database backups.

        Snapshots in Core's backup directory, newest first, with their size, contents and how they were taken; the retention setting; and the Schedules whose Procedure includes a database backup step.

        ``GET /api/backups`` · requires administrator.
        """
        return self.call("GET", "/api/backups", query, None)

    def back_up_database_now(self) -> Any:
        """Back up the database now.

        Queues a database.backup execution: a gzip-compressed SQL snapshot of Core's database is written to the backup directory, then snapshots beyond the retention count are removed. One backup runs at a time.

        ``POST /api/backups`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/backups", None, None)

    def save_backup_settings(self, body: Any) -> Any:
        """Save backup settings.

        retention keeps 1–365 snapshots. Current version required.

        ``PUT /api/backups/settings`` · requires administrator.
        Body schema: ``BackupSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/backups/settings", None, body)

    def delete_database_backup(self, name: str) -> Any:
        """Delete a database backup.

        Removes the snapshot from Core. Audited.

        ``DELETE /api/backups/{name}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/backups/{name}", {"name": name}), None, None)

    def list_backup_repositories(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List backup repositories.

        restic repositories backup policies save to, with the number of policies using each. Passwords and variable values are never returned; envKeys lists the variables that are set.

        ``GET /api/backup-repositories`` · requires administrator.
        """
        return self.call("GET", "/api/backup-repositories", query, None)

    def add_backup_repository(self, body: Any) -> Any:
        """Add a backup repository.

        kind is local (config.path), s3 (config provider aws, minio, b2, r2 or other, endpoint, bucket, prefix and region, with AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY in env), sftp (config host, port, user, path, hostKey as ssh-keyscan prints it, and auth key or password, with SFTP_PRIVATE_KEY or SFTP_PASSWORD in env), rest (config url, ca in PEM and appendOnly, with RESTIC_REST_USERNAME and RESTIC_REST_PASSWORD in env), rclone (config backend, path and options as key = value lines; secret options as lowercase variables in env) or restic (url as restic takes it: an absolute path on the policy's server, or s3:, sftp:, rest:, rclone:, b2:, azure:, gs: or swift: followed by its address). password encrypts the repository and is required; restic needs it to restore. env holds backend credentials such as AWS_ACCESS_KEY_ID, given only to restic. passwordSecret and sharedEnv (variable → name) take the password and variables from shared values instead. A repository that does not exist yet is created by the first backup. 409 when another repository is the same location.

        ``POST /api/backup-repositories`` · requires administrator.
        Body schema: ``BackupRepositoryInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/backup-repositories", None, body)

    def update_backup_repository(self, id: str, body: Any) -> Any:
        """Update a backup repository.

        Current version required. An empty password keeps the saved one; a variable sent with an empty value keeps its saved value, and variables left out are removed.

        ``PUT /api/backup-repositories/{id}`` · requires administrator.
        Body schema: ``BackupRepositoryInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/backup-repositories/{id}", {"id": id}), None, body)

    def get_backup_repository_queue_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Get the backup repository queue settings.

        deadlineSeconds bounds how long a backup, retention, check, measurement or restore waits for a repository other work holds. syncHours synchronizes every enabled repository's catalog that often (0: never); syncError says why it could not.

        ``GET /api/backup-repositories/settings`` · requires administrator.
        """
        return self.call("GET", "/api/backup-repositories/settings", query, None)

    def update_backup_repository_queue_settings(self, body: Any) -> Any:
        """Update the backup repository queue settings.

        deadlineSeconds between 5 seconds and 7 days; syncHours 0–168, run as the administrator saving it. Current version required.

        ``PUT /api/backup-repositories/settings`` · requires administrator.
        Body schema: ``BackupQueueSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/backup-repositories/settings", None, body)

    def test_backup_repository(self, body: Any) -> Any:
        """Test a backup repository.

        Opens a repository from a server's agent without changing it: ready, uninitialized (the first backup creates it), wrong-password or unreachable (after at most 30 seconds). id tests a saved repository and keeps the result; repository tests one being edited, with the saved secrets of id where it leaves them empty.

        ``POST /api/backup-repositories/test`` · requires administrator.
        Body schema: ``BackupRepositoryTest`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/backup-repositories/test", None, body)

    def import_repository_s_snapshots(self, id: str, body: Any) -> Any:
        """Import a repository's snapshots.

        Lists the repository's snapshots from any agent-managed server that can reach it and adds them to the snapshot catalog as imported, with who imported them; nothing in the repository changes. Importing again adds only new snapshots.

        ``POST /api/backup-repositories/{id}/import`` · requires administrator.
        Body schema: ``BackupRepositoryImport`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/backup-repositories/{id}/import", {"id": id}), None, body)

    def measure_backup_repository(self, id: str, body: Any) -> Any:
        """Measure a backup repository.

        Queues backup.maintenance measuring what the repository stores (after deduplication and compression, and before compression) and its snapshot count from a server's agent, without locking it. Maintenance of one repository runs one at a time; the repository shows the last measurement and maintenance running or waiting.

        ``POST /api/backup-repositories/{id}/measure`` · requires administrator.
        Body schema: ``BackupMaintenance`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/backup-repositories/{id}/measure", {"id": id}), None, body)

    def check_backup_repository_s_integrity(self, id: str, body: Any) -> Any:
        """Check a backup repository's integrity.

        Queues backup.maintenance running restic check from a server's agent: mode metadata (default), sampled (reading sample percent of the data, 1–100) or full (reading all data). The repository records the result (verify), with the packs restic named and repair guidance; the execution fails when it is damaged.

        ``POST /api/backup-repositories/{id}/verify`` · requires administrator.
        Body schema: ``BackupMaintenance`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/backup-repositories/{id}/verify", {"id": id}), None, body)

    def set_backup_repository_s_check_schedule(self, id: str, body: Any) -> Any:
        """Set a backup repository's check schedule.

        Checks the repository on a cron schedule (schedule, timezone) in mode and sample from environmentId, through a managed Procedure (Repository check: name, one backup.verify step) and Schedule. An empty schedule removes them.

        ``PUT /api/backup-repositories/{id}/verify-schedule`` · requires administrator.
        Body schema: ``BackupVerifySchedule`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/backup-repositories/{id}/verify-schedule", {"id": id}), None, body)

    def synchronize_backup_repository_s_catalog(self, id: str, body: Any) -> Any:
        """Synchronize a backup repository's catalog.

        Queues backup.maintenance listing the repository's snapshots from a server: snapshots not in the catalog are added as imported, records of snapshots no longer there are removed. The repository does not change.

        ``POST /api/backup-repositories/{id}/sync`` · requires administrator.
        Body schema: ``BackupMaintenance`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/backup-repositories/{id}/sync", {"id": id}), None, body)

    def synchronize_every_catalog(self) -> Any:
        """Synchronize every catalog.

        Queues synchronizing the catalog of every enabled repository, from the server of a policy using it or of its last test; skipped lists those it could not, with why.

        ``POST /api/backup-repositories/sync`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/backup-repositories/sync", None, None)

    def restore_from_backup_repository(self, id: str, body: Any) -> Any:
        """Restore from a backup repository.

        Queues backup.restore: restores a snapshot (an ID or latest), or only a directory of it (path), into target, an empty or new absolute directory on the server, through its agent and backup mounts. Read-only, missing and non-empty targets fail before restic writes. Audited.

        ``POST /api/backup-repositories/{id}/restore`` · requires administrator.
        Body schema: ``BackupRestore`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/backup-repositories/{id}/restore", {"id": id}), None, body)

    def delete_backup_repository(self, id: str) -> Any:
        """Delete a backup repository.

        Removes the repository from WeManageIt, not its data. 409 while a policy saves to it. The catalog keeps its snapshots (snapshotsKept); adding a repository at the same location attaches them again.

        ``DELETE /api/backup-repositories/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/backup-repositories/{id}", {"id": id}), None, None)

    def read_backup_dashboard(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the backup dashboard.

        Totals (policies, servers, repositories, catalog snapshots, measured stored size), runs per UTC day over the last 30 days by outcome with bytes added, the 10 most recent runs with their executions, and enabled policies needing attention: last run not succeeded, no success for 2 days, or never run.

        ``GET /api/backup-dashboard`` · requires administrator.
        """
        return self.call("GET", "/api/backup-dashboard", query, None)

    def read_each_policy_s_recovery_points(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read each policy's recovery points.

        Per policy: server, schedule and next run, the last run's status and error, the last restore test, and for each destination repository in order the newest snapshot, the snapshot count, the repository's immutability and its last integrity check. Each copy has its own freshness; integrity checks do not prove an application restores.

        ``GET /api/backup-recovery-points`` · requires administrator.
        """
        return self.call("GET", "/api/backup-recovery-points", query, None)

    def read_repository_s_replication(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a repository's replication.

        The repository this one copies from, the server that runs the copy, and the last copy's status, message and time.

        ``GET /api/backup-repositories/{id}/replication`` · requires administrator.
        """
        return self.call("GET", self._path("/api/backup-repositories/{id}/replication", {"id": id}), query, None)

    def set_repository_s_replication(self, id: str, body: Any) -> Any:
        """Set a repository's replication.

        from is the repository to copy from (empty stops replicating) and environmentId the agent-managed server that reaches both. Both must be enabled and distinct. Copies add what this repository lacks and never delete. Audited. Schedule copies with the Procedure step backup.replicate.

        ``PUT /api/backup-repositories/{id}/replication`` · requires administrator.
        Body schema: ``BackupReplication`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/backup-repositories/{id}/replication", {"id": id}), None, body)

    def copy_snapshots_into_repository_now(self, id: str, body: Any) -> Any:
        """Copy snapshots into a repository now.

        Copies with restic copy from the configured source, or from in the body, through environmentId; then synchronizes this repository's catalog. Refused when the two repositories need different values of the same backend variable. A canceled copy keeps what it copied; the next continues.

        ``POST /api/backup-repositories/{id}/copy`` · requires administrator.
        Body schema: ``BackupReplication`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/backup-repositories/{id}/copy", {"id": id}), None, body)

    def list_held_snapshots(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List held snapshots.

        Snapshots held through retention, with the reason, who held them and when the hold expires. Expired holds are left out.

        ``GET /api/backup-holds`` · requires administrator.
        """
        return self.call("GET", "/api/backup-holds", query, None)

    def hold_snapshot(self, id: str, body: Any) -> Any:
        """Hold a snapshot.

        Keeps a catalog snapshot through its policy's retention until released or until expiresAt. reason (up to 300 characters) is required. A hold is WeManageIt's protection, not storage immutability. Audited.

        ``PUT /api/backup-snapshots/{id}/hold`` · requires administrator.
        Body schema: ``BackupHoldInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/backup-snapshots/{id}/hold", {"id": id}), None, body)

    def release_held_snapshot(self, id: str) -> Any:
        """Release a held snapshot.

        Its policy's retention may forget it on the next run. Audited.

        ``DELETE /api/backup-snapshots/{id}/hold`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/backup-snapshots/{id}/hold", {"id": id}), None, None)

    def preview_policy_s_retention(self, id: str, body: Any) -> Any:
        """Preview a policy's retention.

        Asks the server's agent what retention would keep and forget in each destination now (restic forget --dry-run), changing nothing. A retention in the body previews a change before saving it. Held snapshots are kept; immutable repositories forget nothing.

        ``POST /api/backup-policies/{id}/retention-preview`` · requires administrator.
        Body schema: ``BackupRetentionPreviewInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/backup-policies/{id}/retention-preview", {"id": id}), None, body)

    def read_repository_s_keys(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a repository's keys.

        Password versions (never the passwords) and the last 20 reveals. With environmentId, the restic keys the repository holds, read through that server's agent (error says why they could not be read). shared marks a password that is a shared value.

        ``GET /api/backup-repositories/{id}/keys`` · requires administrator.
        """
        return self.call("GET", self._path("/api/backup-repositories/{id}/keys", {"id": id}), query, None)

    def rotate_repository_s_key(self, id: str, body: Any) -> Any:
        """Rotate a repository's key.

        Through environmentId's agent: adds a restic key for newPassword (12–1024 characters; empty generates one), checks it opens the repository, removes the old key and makes the new password the one in use. 409 for shared-value passwords or a rotation in progress; 502 with why when the agent could not finish (the new password is kept as a failed version).

        ``POST /api/backup-repositories/{id}/keys/rotate`` · requires administrator.
        Body schema: ``BackupKeyRotation`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/backup-repositories/{id}/keys/rotate", {"id": id}), None, body)

    def revoke_repository_key(self, id: str, key: str, body: Any) -> Any:
        """Revoke a repository key.

        Removes the restic key whose ID starts with key, through environmentId's agent. 409 for the key in use or one the repository does not hold.

        ``POST /api/backup-repositories/{id}/keys/{key}/remove`` · requires administrator.
        Body schema: ``BackupKeyServer`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/backup-repositories/{id}/keys/{key}/remove", {"id": id, "key": key}), None, body)

    def reveal_repository_s_password(self, id: str, body: Any) -> Any:
        """Reveal a repository's password.

        For recovery without Core: the repository and the password in use. Needs a browser session signed in within five minutes and a reason (5–500 characters); each reveal is recorded and audited.

        ``POST /api/backup-repositories/{id}/keys/reveal`` · requires administrator.
        Body schema: ``BackupKeyReveal`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/backup-repositories/{id}/keys/reveal", {"id": id}), None, body)

    def set_policy_s_health_check(self, id: str, body: Any) -> Any:
        """Set a policy's health check.

        url is a Healthchecks.io-compatible ping URL (http or https, without /start, /fail, /log or a query); empty removes it. Stored encrypted, never returned. Runs ping /start, /log for interruptions tried again, then success or /fail (failed, partial, cancelled), with rid set to the execution ID and a summary body.

        ``PUT /api/backup-policies/{id}/healthcheck`` · requires administrator.
        Body schema: ``BackupHealthcheckInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/backup-policies/{id}/healthcheck", {"id": id}), None, body)

    def send_test_ping(self, id: str) -> Any:
        """Send a test ping.

        Sends a /log ping, which does not change the check's state; 502 with the host when it fails.

        ``POST /api/backup-policies/{id}/healthcheck/test`` · requires administrator.
        """
        return self.call("POST", self._path("/api/backup-policies/{id}/healthcheck/test", {"id": id}), None, None)

    def read_bandwidth_limits(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read bandwidth limits.

        limits set for servers, policies and repositories (KiB/s; 0 is none). With environmentId, effective lists each repository's lowest upload and download limit for that server (and policyId's backups, limited to its repositories) with where each comes from.

        ``GET /api/backup-limits`` · requires administrator.
        """
        return self.call("GET", "/api/backup-limits", query, None)

    def set_bandwidth_limit(self, body: Any) -> Any:
        """Set a bandwidth limit.

        scope server, policy or repository; target its ID; uploadKiB and downloadKiB 0–10000000. Both 0 removes the limit. Agents apply them as restic's --limit-upload and --limit-download.

        ``PUT /api/backup-limits`` · requires administrator.
        Body schema: ``BackupLimit`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/backup-limits", None, body)

    def read_backup_gate(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the backup gate.

        mode off, warn or block; maxAgeHours, copies (repositories) and verifyDays updates require of the data they change.

        ``GET /api/backup-gate`` · requires administrator.
        """
        return self.call("GET", "/api/backup-gate", query, None)

    def update_backup_gate(self, body: Any) -> Any:
        """Update the backup gate.

        Current version required. Image updates (on request and automatic) and vulnerability fixes check it.

        ``PUT /api/backup-gate`` · requires administrator.
        Body schema: ``BackupGate`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/backup-gate", None, body)

    def check_backup_gate(self, body: Any) -> Any:
        """Check the backup gate.

        The gate's verdict for updating a container (target: its name), a saved stack (its ID) or the server's packages (kind host): each piece of data it changes, with its latest copy, copies within the limit, latest passed restore test, and why it fails. An unverified or unknown backup fails.

        ``POST /api/backup-gate/check`` · requires administrator.
        Body schema: ``BackupGateInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/backup-gate/check", None, body)

    def read_backup_coverage(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read backup coverage.

        For each agent server: the server, its Docker volumes and containers (through their volume and bind mounts), the enabled policies covering each, the latest successful copy and passed restore test, and a status: protected, unverified (no passed restore test within verifyDays, default 30), stale (no copy within staleHours, default 48), unprotected, or stateless. totals counts them.

        ``GET /api/backup-coverage`` · requires administrator.
        """
        return self.call("GET", "/api/backup-coverage", query, None)

    def list_backup_snapshots(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List backup snapshots.

        The snapshot catalog of every repository, newest first. Filters: policy, repository (IDs), host, from and to (RFC 3339; from inclusive), provenance (backup or imported). limit 1–200 (default 50); nextCursor continues the list as cursor, empty at the end. hosts lists every host in the catalog.

        ``GET /api/backup-snapshots`` · requires administrator.
        """
        return self.call("GET", "/api/backup-snapshots", query, None)

    def remove_snapshot_s_catalog_record(self, id: str, body: Any) -> Any:
        """Remove a snapshot's catalog record.

        Removes the record from WeManageIt's catalog when confirm is the snapshot's short ID (first 8 characters); audited. The snapshot stays in its repository, and synchronizing the catalog records it again while it is there. Snapshots leave repositories through retention.

        ``DELETE /api/backup-snapshots/{id}`` · requires administrator.
        Body schema: ``BackupRemoveRecord`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/backup-snapshots/{id}", {"id": id}), None, body)

    def browse_backup_snapshot(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Browse a backup snapshot.

        Lists the directory path (default /, as restic names snapshot paths) of a catalog snapshot through the server that made it while online, or environmentId's agent; another server (origin false) also needs confirmServer set to its name, since it receives the repository's credentials. Never chosen automatically. Entries carry type, size, mode, modification time, owner and link target; at most 5000 (truncated). 404 when the snapshot has no such directory; 409 when its repository was removed or no agent is online. The repository is not locked or changed.

        ``GET /api/backup-snapshots/{id}/browse`` · requires administrator.
        """
        return self.call("GET", self._path("/api/backup-snapshots/{id}/browse", {"id": id}), query, None)

    def issue_backup_download_ticket(self, id: str, body: Any) -> Any:
        """Issue a backup download ticket.

        Issues a ticket for path (absolute, without .. parts) in the snapshot: a file, or with archive a directory as ZIP, through the server browsing would use (environmentId, plus confirmServer for a server that did not make the snapshot); the audit entry records whether the stream completed. url works once, for the same user, until expiresAt (one minute).

        ``POST /api/backup-snapshots/{id}/download`` · requires administrator.
        Body schema: ``BackupDownloadInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/backup-snapshots/{id}/download", {"id": id}), None, body)

    def test_restoring_backup_snapshot(self, id: str, body: Any) -> Any:
        """Test restoring a backup snapshot.

        Queues backup.restoretest: restores the snapshot (or paths of it) into a temporary directory on the server (environmentId, or as browsing chooses), has restic verify it, reads every file back against the snapshot's listing, removes the directory, and records the outcome. Fails unless the data came back intact.

        ``POST /api/backup-snapshots/{id}/restore-test`` · requires administrator.
        Body schema: ``BackupRestoreTestInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/backup-snapshots/{id}/restore-test", {"id": id}), None, body)

    def list_backup_restore_tests(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List backup restore tests.

        Newest first, by snapshot or policy (IDs); limit 1–200 (default 50). Each has its recovery checks (the policy's check hooks, run on the restored data) and evidence: manifest digest of every file read back and the measured recovery time.

        ``GET /api/backup-restore-tests`` · requires administrator.
        """
        return self.call("GET", "/api/backup-restore-tests", query, None)

    def download_restore_test_evidence(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Download restore test evidence.

        The restore test as a JSON attachment named after the snapshot and time: the exact snapshot, files read back, problems, checks with their output, manifest digest and recovery time.

        ``GET /api/backup-restore-tests/{id}/evidence`` · requires administrator.
        """
        return self.call("GET", self._path("/api/backup-restore-tests/{id}/evidence", {"id": id}), query, None)

    def list_protected_containers_and_machines(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List protected containers and machines.

        Every container and machine with recovery points in the catalog (container and machine sources), with its server, policies, number of points, newest point (latestId) and last restore test.

        ``GET /api/backup-recovery/items`` · requires administrator.
        """
        return self.call("GET", "/api/backup-recovery/items", query, None)

    def list_container_s_or_machine_s_recovery_points(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a container's or machine's recovery points.

        kind container with name and host, or kind machine with name (its host). Newest first, with repository, policy, size, whether the capture saved the image, holds and the last restore test. With at (RFC 3339), selected is the point to restore for that time: the newest at or before it.

        ``GET /api/backup-recovery/timeline`` · requires administrator.
        """
        return self.call("GET", "/api/backup-recovery/timeline", query, None)

    def list_server_s_disks_for_bare_metal_restore(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a server's disks for a bare-metal restore.

        The disks environmentId's agent sees, with size, model, serial, partitions and what is mounted from them. The agent must run in a recovery environment (-recovery) or with -machine-backups.

        ``GET /api/backup-recovery/disks`` · requires administrator.
        """
        return self.call("GET", "/api/backup-recovery/disks", query, None)

    def plan_container_restore(self, body: Any) -> Any:
        """Plan a container restore.

        Plans restoring a container capture (snapshotId of its data snapshot) with a dry run on environmentId (default: the server that made it). mode alongside creates it as name (default the original) with new volumes <volume>-restored-<id> and bind mounts' data under bindRoot (empty or new directories; original bind paths are never written); replace (its own server only) stops the original, renames it <name>-replaced-<id> and keeps it. The plan says how the image arrives (present, load from the capture, pull by digest), each volume, bind mount, network and published port, and the conflicts that stop it (name or port in use, existing volumes, missing host paths). dropPorts leaves published ports out; start starts it. Expires after an hour.

        ``POST /api/backup-recovery/container/plan`` · requires administrator.
        Body schema: ``BackupContainerPlanInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/backup-recovery/container/plan", None, body)

    def plan_bare_metal_restore(self, body: Any) -> Any:
        """Plan a bare-metal restore.

        Plans rebuilding a machine from its image (snapshotId of its files or layout snapshot) on environmentId, a server booted into a recovery environment, with disks mapping each of the machine's disks to a disk there (at least as large, nothing mounted from it). The plan lists the disks it erases, every step (partition tables, LVM, file systems with their UUIDs, the restore, the bootloader and initramfs) and why it cannot run (unsupported layouts such as RAID, ZFS, Btrfs or LUKS). newIdentity removes the restored agent identity. Expires after an hour.

        ``POST /api/backup-recovery/machine/plan`` · requires administrator.
        Body schema: ``BackupMachinePlanInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/backup-recovery/machine/plan", None, body)

    def read_container_or_machine_restore_plan(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a container or machine restore plan.

        status is planned, queued, restored, failed or changed (the server or snapshot changed after review; nothing was written). result is the agent's result once it ran: its steps and what it created.

        ``GET /api/backup-recovery/plans/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/backup-recovery/plans/{id}", {"id": id}), query, None)

    def run_reviewed_container_or_machine_restore(self, id: str, body: Any) -> Any:
        """Run a reviewed container or machine restore.

        Queues backup.recovery for the reviewed plan, once: digest must match and the plan must have no conflicts; replacing a container needs confirm, its name, and a bare-metal restore the machine's host name, since its disks are erased. The execution plans again and restores only if nothing changed since the review. Audited.

        ``POST /api/backup-recovery/plans/{id}/run`` · requires administrator.
        Body schema: ``BackupRunPlan`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/backup-recovery/plans/{id}/run", {"id": id}), None, body)

    def read_capture_s_manifest(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a capture's manifest.

        The manifest a container or machine capture saved with its data: for a container its image, mounts, networks and Compose project (the inspect document is left out), for a machine its disks, partition tables, LVM groups, mounts, boot mode, loader and anything a bare-metal restore cannot rebuild. Read through environmentId's agent or as browsing chooses.

        ``GET /api/backup-snapshots/{id}/manifest`` · requires administrator.
        """
        return self.call("GET", self._path("/api/backup-snapshots/{id}/manifest", {"id": id}), query, None)

    def test_restoring_container(self, id: str, body: Any) -> Any:
        """Test restoring a container.

        Queues backup.recoverytest: restores the container capture into temporary volumes on environmentId (default its own server), runs it without a network or published ports for window seconds (5–600, default 30), passes when it stays running and, with a health check, is healthy, then removes the container and its data. Recorded with the restore tests.

        ``POST /api/backup-snapshots/{id}/container-test`` · requires administrator.
        Body schema: ``BackupContainerTestInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/backup-snapshots/{id}/container-test", {"id": id}), None, body)

    def test_machine_image(self, id: str, body: Any) -> Any:
        """Test a machine image.

        Queues backup.recoverytest: restores /boot and /etc of a filesystem machine image into a temporary directory on environmentId (default the server that made it) and checks it could boot: a kernel and initramfs, the bootloader's configuration, fstab's file systems among those recorded, and a layout a bare-metal restore can rebuild. Recorded with the restore tests.

        ``POST /api/backup-snapshots/{id}/machine-test`` · requires administrator.
        Body schema: ``BackupMachineTestInput`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/backup-snapshots/{id}/machine-test", {"id": id}), None, body)

    def plan_backup_restore(self, body: Any) -> Any:
        """Plan a backup restore.

        Plans restoring a catalog snapshot, or paths of it, to the original location (destination original, overwrite never, if-changed, if-newer or always) or into an empty or new directory (destination directory, target) with a dry run on the server browsing would use (environmentId, plus confirmServer for another server). A plan onto another server has confirm set to that server's name. Nothing is written. The plan lists what is new, overwritten and unchanged; it expires after an hour.

        ``POST /api/backup-restores/plan`` · requires administrator.
        Body schema: ``BackupRestorePlanInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/backup-restores/plan", None, body)

    def read_backup_restore_plan(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a backup restore plan.

        status is planned, queued, restored, incomplete, partial (some paths skipped or failed), failed or changed (the destination changed after review, nothing written). sources lists each path: planned, restored, incomplete, failed or skipped, such as in use by running containers, with why.

        ``GET /api/backup-restores/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/backup-restores/{id}", {"id": id}), query, None)

    def run_reviewed_backup_restore(self, id: str, body: Any) -> Any:
        """Run a reviewed backup restore.

        Queues backup.restore for the reviewed plan, once: digest must match; an original-location restore needs confirm, the snapshot's short ID. The execution plans again and restores only if nothing changed since the review. Audited.

        ``POST /api/backup-restores/{id}/run`` · requires administrator.
        Body schema: ``BackupRunPlan`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/backup-restores/{id}/run", {"id": id}), None, body)

    def list_backup_policies(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List backup policies.

        Policies with their server, sources, hooks, repositories in priority order, schedule, next run (from its Schedule) and last run. Variable values are never returned.

        ``GET /api/backup-policies`` · requires administrator.
        """
        return self.call("GET", "/api/backup-policies", query, None)

    def create_backup_policy(self, body: Any) -> Any:
        """Create a backup policy.

        environmentId must be a server running the agent with -backups; hooks and command sources also need -backup-commands. Sources: path (absolute paths), volume, volumes (every Docker volume when it runs, except skip) and command (its output saved as filename). excludes are restic patterns. destinations are 1–8 repositories, saved to in order, each independently. env holds variables for hooks and commands, redacted from output. schedule is a five-field cron expression in timezone; it creates a Procedure and Schedule named after the policy.

        ``POST /api/backup-policies`` · requires administrator.
        Body schema: ``BackupPolicyInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/backup-policies", None, body)

    def preview_backup_policy_s_sources(self, body: Any) -> Any:
        """Preview a backup policy's sources.

        Asks the server which sources it can back up now: each path, volume (the volumes source expanded to every volume) and command, protected or skipped with the reason. Runs nothing. 400 with the server's error when it cannot answer.

        ``POST /api/backup-policies/preview`` · requires administrator.
        Body schema: ``BackupPreviewInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/backup-policies/preview", None, body)

    def read_backup_policy(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a backup policy.

        The policy and its last 50 runs with their per-destination and per-source results, hooks, and the volumes added or removed since the run before.

        ``GET /api/backup-policies/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/backup-policies/{id}", {"id": id}), query, None)

    def update_backup_policy(self, id: str, body: Any) -> Any:
        """Update a backup policy.

        Current version required. Variables follow the repositories' write-only rules. Changing or clearing schedule updates or removes its Procedure and Schedule; disabling the policy disables its Schedule.

        ``PUT /api/backup-policies/{id}`` · requires administrator.
        Body schema: ``BackupPolicyInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/backup-policies/{id}", {"id": id}), None, body)

    def delete_backup_policy(self, id: str) -> Any:
        """Delete a backup policy.

        Removes the policy, its run history, Procedure and Schedule. Snapshots stay in the repositories.

        ``DELETE /api/backup-policies/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/backup-policies/{id}", {"id": id}), None, None)

    def back_up_now(self, id: str) -> Any:
        """Back up now.

        Queues a backup.run execution, also for a disabled policy: pre hooks, each source to each repository in order, post hooks. It fails when any source or repository failed, and records the run.

        ``POST /api/backup-policies/{id}/run`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/backup-policies/{id}/run", {"id": id}), None, None)

    def list_servers_backups(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Servers' backups.

        For each agent Server, rolled up from the policies that back it up: status (unprotected, never, failed, partial, running, overdue or protected; overdue is no success within staleHours, 48), the newest run of its enabled policies with its error and execution, the last success, the soonest scheduled run, every policy (enabled or not) with its sources, schedule, retention, repositories and newest run, and the count and newest time of its recovery points in the catalog.

        ``GET /api/backup-servers`` · requires administrator.
        """
        return self.call("GET", "/api/backup-servers", query, None)

    def read_server_s_backups(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Server's backups.

        The Server's backups as listed, with its 20 newest recovery points: time, policy, repository, paths and size. 404 when the Server is not an agent Server that can back up.

        ``GET /api/backup-servers/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/backup-servers/{id}", {"id": id}), query, None)

    def back_up_server_now(self, id: str) -> Any:
        """Back up a Server now.

        Queues a backup.run execution of each enabled policy that backs up the Server, as each policy's Back Up Now does. Policies already running are listed in running and left to finish. 400 when no enabled policy backs it up.

        ``POST /api/backup-servers/{id}/run`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/backup-servers/{id}/run", {"id": id}), None, None)

    def list_imports(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List imports.

        The last 100 scans of Komodo or Portainer, newest first; items counts applied items.

        ``GET /api/imports`` · requires administrator.
        """
        return self.call("GET", "/api/imports", query, None)

    def scan_komodo_or_portainer(self, body: Any) -> Any:
        """Scan Komodo or Portainer.

        Reads the source once and saves what it found, encrypted, with a plan. Komodo: address with an API key and secret (an administrator's, so secrets and accounts are included), or resource TOML files. Portainer: address with an access token. Credentials are not stored. 400 reports why the source could not be read.

        ``POST /api/imports`` · requires administrator.
        Body schema: ``ImportSource`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/imports", None, body)

    def read_import_plan(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an import plan.

        Servers with their environment mapping (saved, or by matching name), and every item with its status: new, exists (skipped), unmapped (its server is not mapped) or unsupported, notes and the result of earlier applies. Secrets are never returned.

        ``GET /api/imports/{id}`` · requires administrator.
        """
        return self.call("GET", self._path("/api/imports/{id}", {"id": id}), query, None)

    def map_source_servers_to_environments(self, id: str, body: Any) -> Any:
        """Map source servers to environments.

        servers maps source server names to Docker environment IDs; an empty ID leaves a server unmapped. Current version required.

        ``PUT /api/imports/{id}/mapping`` · requires administrator.
        Body schema: ``ImportMapping`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/imports/{id}/mapping", {"id": id}), None, body)

    def apply_import(self, id: str, body: Any) -> Any:
        """Apply an import.

        Creates the selected items in dependency order through the API as you, and records each result. Existing resources are never changed. deploy starts containers and deploys stacks that ran at the source. Importing users needs a recent browser sign-in. Current version required.

        ``POST /api/imports/{id}/apply`` · requires administrator.
        Body schema: ``ImportApply`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/imports/{id}/apply", {"id": id}), None, body)

    def delete_import(self, id: str) -> Any:
        """Delete an import.

        Removes the saved scan and its secrets; imported resources stay.

        ``DELETE /api/imports/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/imports/{id}", {"id": id}), None, None)

    def plan_moving_workload(self, body: Any) -> Any:
        """Plan moving a workload.

        Checks moving a saved Compose stack (kind stack, id), a Git deployment (kind git, the repository id) or a standalone container (kind container, environmentId and container name) to the destination environment, against both engines now: its containers, the volumes and directory bind mounts whose data is copied (and those that are not, with reasons), the networks created, published ports, warnings and blockers. Changes nothing.

        ``POST /api/moves/plan`` · requires administrator.
        Body schema: ``MoveRequest`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/moves/plan", None, body)

    def move_workload(self, body: Any) -> Any:
        """Move a workload.

        Queues a workload.move execution: stop on the source, create on the destination without starting, copy volume and directory bind mount data with owners and permissions, start, and check it runs and is healthy, then remove the source's containers (removeSource) or keep them stopped without restarting. Source volumes are kept. Saved stacks and deployments keep their IDs. A failure rolls back. 409 when the plan has blockers. 403 for a Stack with Stack commands unless the caller may set commands on the destination Server (an instance administrator acting as themselves who may write to it and deploy the Stack).

        ``POST /api/moves`` · requires administrator.
        Body schema: ``MoveRequest`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/moves", None, body)

    def vulnerability_overview(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Vulnerability overview.

        Open findings by severity (not resolved or disputed), uncertain and disputed counts, the scanner and its advisory database (version, update time, next update, source, stale against maxAgeHours), the settings, and every SBOM with its last scan, open findings and where it is used.

        ``GET /api/vulnerabilities`` · requires any role.
        """
        return self.call("GET", "/api/vulnerabilities", query, None)

    def save_vulnerability_settings(self, body: Any) -> Any:
        """Save vulnerability settings.

        autoScan scans servers whose images changed (checked every five minutes and after pulls, deployments and builds). scope is containers (images used by containers) or images (every image). maxAgeHours (1–8760) marks results stale when the database is older. autoRefresh downloads the database when it is due; turn it off for offline installations. dbRepository is an optional registry mirror. Current version required.

        ``PUT /api/vulnerabilities/settings`` · requires administrator.
        Body schema: ``VulnerabilitySettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/vulnerabilities/settings", None, body)

    def scan_server(self, body: Any) -> Any:
        """Scan a server.

        Queues a vulnerability.scan execution: an SBOM is made once per image ID and platform (docker save, then Trivy), agent servers with -host-root also send their package databases for a host SBOM, and every SBOM is matched against the advisory database. host=true reports servers without an agent as failures.

        ``POST /api/vulnerabilities/scan`` · requires administrator.
        Body schema: ``VulnerabilityScanRequest`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/vulnerabilities/scan", None, body)

    def refresh_advisory_database(self) -> Any:
        """Refresh the advisory database.

        Queues a vulnerability.refresh execution: downloads the database (from dbRepository when set), then matches every stored SBOM again, so new advisories show without scanning servers.

        ``POST /api/vulnerabilities/refresh`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/vulnerabilities/refresh", None, None)

    def list_findings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List findings.

        Most severe first. Query: state open (default; not resolved or disputed), uncertain, disputed, resolved or all; severity (comma-separated); environment; artifact; fixable=true; fix (a fix state: available, likely, update-insufficient, no-fix, no-candidate or unchecked); ingress public (unauthenticated or authenticated), unauthenticated, authenticated or private, from the evidence of installed plugins that report exposure (such as Pangolin) for the workloads using it; q (advisory, alias, package or SBOM name); limit (1–500, default 100) and offset. Each finding lists the resources using its SBOM. image (repeatable) keeps findings in those image references.

        ``GET /api/vulnerabilities/findings`` · requires any role.
        """
        return self.call("GET", "/api/vulnerabilities/findings", query, None)

    def read_finding(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a finding.

        Adds each scanner's evidence (scanner and adapter version, advisory database, status, fixed version, severity, data source) and the history: detected, changed, resolved, reopened, disputed.

        ``GET /api/vulnerabilities/findings/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/vulnerabilities/findings/{id}", {"id": id}), query, None)

    def read_whether_updates_fix_finding(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read whether updates fix a finding.

        The finding's fix state (available, likely, update-insufficient, no-fix, no-candidate or unchecked), its recheck date when it has no fix, and every update checked for it: the same tag at a newer digest (image-digest) or a newer tag on the same track (image-tag), with its risk, the image's change (digest, patch, minor or major), findings it would add, and a verdict for each finding of the image it replaces (clears, still-affected or unknown) with the evidence.

        ``GET /api/vulnerabilities/findings/{id}/fixes`` · requires any role.
        """
        return self.call("GET", self._path("/api/vulnerabilities/findings/{id}/fixes", {"id": id}), query, None)

    def list_fix_candidates(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List fix candidates.

        Updates checked for open findings, lowest risk first; environment and artifact filter. Limited to the servers the user may see.

        ``GET /api/vulnerabilities/candidates`` · requires any role.
        """
        return self.call("GET", "/api/vulnerabilities/candidates", query, None)

    def check_for_fixes(self, body: Any) -> Any:
        """Check for fixes.

        Queues a vulnerability.candidates execution for a server (environmentId), an SBOM (artifactId, on every server running it) or a finding (findingId). For each vulnerable image a container runs it asks the registry for the tag's current digest and for newer tags on the same track (within the policy's patching.tags reach, at most maxPerImage), pulls each candidate by digest (so the running tag does not move), makes its SBOM, matches it and records which findings it clears. Candidate images pulled only for the check are removed again unless patching.keepPulled is set; their findings are not counted until they run. With patching.autoCheck, servers are also checked after each scan.

        ``POST /api/vulnerabilities/candidates/check`` · requires operator or administrator.
        Body schema: ``CandidateCheck`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/vulnerabilities/candidates/check", None, body)

    def dispute_finding(self, id: str, body: Any) -> Any:
        """Dispute a finding.

        disputed=true with a note marks it disputed (such as a false positive); it keeps its evidence and leaves the open counts. disputed=false withdraws the dispute. Recorded in its history and audited.

        ``PUT /api/vulnerabilities/findings/{id}/dispute`` · requires administrator.
        Body schema: ``Dispute`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/vulnerabilities/findings/{id}/dispute", {"id": id}), None, body)

    def import_s_b_o_m(self, body: Any) -> Any:
        """Import an SBOM.

        content is a CycloneDX or SPDX JSON SBOM (up to 32 MiB), kept by its content hash, then scanned in a queued vulnerability.rescan execution.

        ``POST /api/vulnerabilities/sboms`` · requires administrator.
        Body schema: ``SBOMImport`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/vulnerabilities/sboms", None, body)

    def read_s_b_o_m(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an SBOM.

        The SBOM's identity (image ID and platform, server, or content hash), digests, components, operating system, coverage and notes, where it is used, and its last 50 scans.

        ``GET /api/vulnerabilities/artifacts/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/vulnerabilities/artifacts/{id}", {"id": id}), query, None)

    def download_s_b_o_m(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Download an SBOM.

        format cyclonedx (default for generated SBOMs) or spdx (converted by Trivy); imported SBOMs download in their own format.

        ``GET /api/vulnerabilities/artifacts/{id}/sbom`` · requires any role.
        """
        return self.call("GET", self._path("/api/vulnerabilities/artifacts/{id}/sbom", {"id": id}), query, None)

    def search_software_inventory(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Search the software inventory.

        Packages of the SBOMs vulnerability scans keep, grouped by name, version and ecosystem, across the Servers in the caller's vulnerability scope, with how many Servers and Stacks run each and up to 25 places it runs. Query: q (words in the name, source package or purl), name (exact, also matching the source package, so openssl finds libssl3), version (a prefix such as 3.0 or 3.0.*, or a comparison such as >=3.0.0 or <3.1), ecosystem (deb, apk, rpm, npm, pypi, golang…), license, server, stack, limit (1–5000, default 100) and offset.

        ``GET /api/vulnerabilities/software`` · requires any role.
        """
        return self.call("GET", "/api/vulnerabilities/software", query, None)

    def read_server_s_software(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Server's software.

        The Server's host packages and each image its containers run, with their packages (a page: limit, default 100, and offset; filters q, name, version, ecosystem, license, artifact). host is the last scan's host coverage: covered, failed or not-agent. 404 outside the caller's scope.

        ``GET /api/vulnerabilities/software/servers/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/vulnerabilities/software/servers/{id}", {"id": id}), query, None)

    def export_server_s_software(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Export a Server's software.

        One document for the whole Server: format cyclonedx (CycloneDX 1.6, default; a component per SBOM with its packages nested) or spdx (SPDX 2.3 JSON; the Server CONTAINS each SBOM, which CONTAINS its packages). Audited.

        ``GET /api/vulnerabilities/software/servers/{id}/export`` · requires any role.
        """
        return self.call("GET", self._path("/api/vulnerabilities/software/servers/{id}/export", {"id": id}), query, None)

    def read_stack_s_software(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a Stack's software.

        The images the Stack's containers run on its Server, with their packages; the same query as a Server's software.

        ``GET /api/vulnerabilities/software/stacks/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/vulnerabilities/software/stacks/{id}", {"id": id}), query, None)

    def export_stack_s_software(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Export a Stack's software.

        As the Server export, for the Stack's images. Audited.

        ``GET /api/vulnerabilities/software/stacks/{id}/export`` · requires any role.
        """
        return self.call("GET", self._path("/api/vulnerabilities/software/stacks/{id}/export", {"id": id}), query, None)

    def delete_s_b_o_m(self, id: str) -> Any:
        """Delete an SBOM.

        Deletes the SBOM with its findings and history. An image or server still in use gets a new SBOM at its next scan.

        ``DELETE /api/vulnerabilities/artifacts/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/vulnerabilities/artifacts/{id}", {"id": id}), None, None)

    def read_vulnerability_policy(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the vulnerability policy.

        Server criticality, remediation targets in days per priority, threat intelligence feeds, whether exceptions need a second approver, and the build and deployment gates.

        ``GET /api/vulnerabilities/policy`` · requires any role.
        """
        return self.call("GET", "/api/vulnerabilities/policy", query, None)

    def save_vulnerability_policy(self, body: Any) -> Any:
        """Save the vulnerability policy.

        criticality maps environment IDs to low, medium, high or critical (medium when unset). sla gives days to remediate for P1–P4 (1–3650). gate.deployments and gate.builds are off, warn or block; gate.priority blocks findings at or above P1–P4; gate.kev blocks known exploited ones; gate.stale, gate.unsupported and gate.failed (allow, warn or block) handle images whose scan is stale, unsupported or impossible. Recomputes priorities and due dates. Shares the settings version.

        ``PUT /api/vulnerabilities/policy`` · requires administrator.
        Body schema: ``VulnerabilityPolicy`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/vulnerabilities/policy", None, body)

    def refresh_exploitation_data(self) -> Any:
        """Refresh exploitation data.

        Queues a vulnerability.intel execution: downloads the CISA Known Exploited Vulnerabilities catalog and FIRST EPSS scores from the policy's feeds, then recomputes priorities and re-evaluates exceptions. Also runs daily when automatic downloads are on.

        ``POST /api/vulnerabilities/intel/refresh`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/vulnerabilities/intel/refresh", None, None)

    def update_finding_s_workflow(self, id: str, body: Any) -> Any:
        """Update a finding's workflow.

        state is new, investigating, fix_pending, mitigated (needs a note describing the mitigation) or verified (only once a scan no longer reports it); accepted comes from an approved risk acceptance. ownerId assigns an active user ('' clears it). dueAt sets a due date; resetDue returns it to the priority's remediation target. Recorded in the finding's history.

        ``PUT /api/vulnerabilities/findings/{id}/workflow`` · requires operator or administrator.
        Body schema: ``WorkflowUpdate`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/vulnerabilities/findings/{id}/workflow", {"id": id}), None, body)

    def list_exceptions(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List exceptions.

        Risk acceptances, suppressions and gate exceptions, pending first, with their scope, justification, requester, decision, expiry, the findings they cover now, what they were approved for (snapshot) and why they need review when covered findings changed.

        ``GET /api/vulnerabilities/exceptions`` · requires any role.
        """
        return self.call("GET", "/api/vulnerabilities/exceptions", query, None)

    def request_exception(self, body: Any) -> Any:
        """Request an exception.

        kind accept (risk accepted) or suppress (not applicable) needs an advisory, optionally a package, scoped to all, an environment or an artifact (scopeId). kind gate lets deployments to an environment or of an image (artifact) through the gate. justification up to 2000 characters; expiresAt within a year. Takes effect once an administrator approves it. A restrict-network mitigation may add containment {plugin, connection, values}: an installed plugin that contributes containment (such as Pangolin) checks the values and restricts access from approval until the mitigation ends or, with restoreWhen fixed, until rescans resolve its findings.

        ``POST /api/vulnerabilities/exceptions`` · requires operator or administrator.
        Body schema: ``ExceptionRequest`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/vulnerabilities/exceptions", None, body)

    def approve_or_reject_exception(self, id: str, body: Any) -> Any:
        """Approve or reject an exception.

        Approving records the matching findings' versions, fixed versions, highest severity and exploitation as the exception's snapshot; findings that later differ are no longer covered. With secondApprover in the policy, nobody approves their own request. 400 when no finding matches. Approving a mitigation with a containment has its plugin apply it first; 502 leaves the mitigation pending when the plugin cannot.

        ``PUT /api/vulnerabilities/exceptions/{id}/decision`` · requires administrator.
        Body schema: ``ExceptionDecision`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/vulnerabilities/exceptions/{id}/decision", {"id": id}), None, body)

    def revoke_exception(self, id: str) -> Any:
        """Revoke an exception.

        Administrators revoke approved or pending exceptions; operators withdraw their own pending requests. Covered findings become open again.

        ``DELETE /api/vulnerabilities/exceptions/{id}`` · requires operator or administrator.
        """
        return self.call("DELETE", self._path("/api/vulnerabilities/exceptions/{id}", {"id": id}), None, None)

    def list_gate_decisions(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List gate decisions.

        The last decisions (limit 1–500, default 100), newest first: build or deployment, server, subject, execution, passed, warned or blocked, the reasons and the exceptions used. Every decision is also audited.

        ``GET /api/vulnerabilities/gate`` · requires any role.
        """
        return self.call("GET", "/api/vulnerabilities/gate", query, None)

    def list_remediation_plans(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List remediation plans.

        Newest first (up to 500), with their items, review and lastRun (the latest run's status and times). Archived plans are left out; archived=true lists only them.

        ``GET /api/vulnerabilities/plans`` · requires any role.
        """
        return self.call("GET", "/api/vulnerabilities/plans", query, None)

    def archive_remediation_plans(self, body: Any) -> Any:
        """Archive remediation plans.

        Archives up to 500 plans by ID: they leave the list, keep their runs, approvals and audit history, and are not changed, dry-run, approved or run until restored. Plans waiting in Approvals or with a run scheduled, queued or running are skipped, with the reason, and the rest are archived. Each plan is recorded in the audit log (vulnerability.plan.archive; refused for skipped plans). Also done by the policy's retention.planArchiveDays.

        ``POST /api/vulnerabilities/plans/archive`` · requires administrator.
        Body schema: ``PlanSelection`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/vulnerabilities/plans/archive", None, body)

    def restore_archived_remediation_plans(self, body: Any) -> Any:
        """Restore archived remediation plans.

        Returns archived plans to the list with the status they had; plans not archived are skipped with the reason. Recorded in the audit log (vulnerability.plan.restore).

        ``POST /api/vulnerabilities/plans/restore`` · requires administrator.
        Body schema: ``PlanSelection`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/vulnerabilities/plans/restore", None, body)

    def generate_remediation_plan(self, body: Any) -> Any:
        """Generate a remediation plan.

        Groups the open findings matching filter (environment, artifact, priority, severity, or findings: a list of finding IDs) into steps, saved as a version 2 plan with a summary (what it clears with checked updates, what it probably clears, what remains and why, its risk and an estimated downtime) and each step's inputs digest, so runs skip steps whose findings or update changed (stale). Steps: upgrade-packages on servers with a suggested command, install-packages with the package versions a server's fix check found to clear them, kernel-upgrade on Debian and Ubuntu servers for findings on versioned kernel packages (installs the installed kernel metapackages apt offers newer, then restarts as patching.reboot allows; the step ends manual with the old kernel's removal, apt-get autoremove --purge, left to a person, and the findings fix pending until a scan after the new kernel runs no longer reports them), update-image when a checked fix candidate clears them (the lowest-risk update that clears the most; tag changes of Compose services excepted), use-fixed-image when a newer scanned image of the repository no longer has them, rebuild with a saved build of the repository, rebuild-image, mitigated (recorded mitigations) and no-fix (no fixed version exists). Saved as a draft.

        ``POST /api/vulnerabilities/plans`` · requires operator or administrator.
        Body schema: ``PlanRequest`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/vulnerabilities/plans", None, body)

    def read_remediation_plan(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a remediation plan.

        ``GET /api/vulnerabilities/plans/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/vulnerabilities/plans/{id}", {"id": id}), query, None)

    def review_remediation_plan(self, id: str, body: Any) -> Any:
        """Review a remediation plan.

        Marks a draft (or rejected) plan reviewed, with an optional note. 409 when the policy approves plans in Approvals (patching.approval.mode approvals), and with patching.approval.noSelfApproval when the reviewer set the plan's override or Procedure substitutions.

        ``PUT /api/vulnerabilities/plans/{id}/review`` · requires administrator.
        Body schema: ``PlanReview`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/vulnerabilities/plans/{id}/review", {"id": id}), None, body)

    def set_remediation_plan_s_substitutions_and_override(self, id: str, body: Any) -> Any:
        """Set a remediation plan's substitutions and override.

        procedures maps the plan's step numbers (from 0) to Procedures run instead; override is the reason it may run outside the required maintenance windows. Both are approved with the plan: the plan returns to draft (an open approval no longer counts) and is reviewed or approved again, by another administrator with noSelfApproval. Not for stale or automatic plans.

        ``PUT /api/vulnerabilities/plans/{id}/amendment`` · requires administrator.
        Body schema: ``PlanAmendment`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/vulnerabilities/plans/{id}/amendment", {"id": id}), None, body)

    def exclude_steps_of_remediation_plan(self, id: str, body: Any) -> Any:
        """Exclude steps of a remediation plan.

        Excludes the steps listed (from 0), or without steps every executable step on environmentId, for the Compose project project or the container container; those narrow a listed step to part of it. reason is required. Excluded steps, servers and containers never run and a run records them as excluded or manual, not failed. Excluding only shrinks the plan, so it keeps its review or approval (a waiting approval's description is updated). Audited as vulnerability.plan.exclude. Plans list automatic exclusions too: containers of Compose projects that are not saved Stacks (auto true), which give way to a substituted Procedure.

        ``PUT /api/vulnerabilities/plans/{id}/exclusions`` · requires administrator.
        Body schema: ``ExcludeRequest`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/vulnerabilities/plans/{id}/exclusions", {"id": id}), None, body)

    def undo_exclusion(self, id: str, index: str) -> Any:
        """Undo an exclusion.

        index is the exclusion's position in exclusions. The plan covers more than was approved, so it returns to draft and is reviewed or approved again, by another administrator with noSelfApproval. 409 for automatic exclusions, stale or automatic plans, and while a run of the plan is scheduled, queued or running.

        ``DELETE /api/vulnerabilities/plans/{id}/exclusions/{index}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/vulnerabilities/plans/{id}/exclusions/{index}", {"id": id, "index": index}), None, None)

    def dry_run_remediation_plan(self, id: str) -> Any:
        """Dry-run a remediation plan.

        Queues a vulnerability.dryrun execution that checks every step without changing anything: whether it still matches what it was planned from, the maintenance window, the backup gate, that the registry still serves the checked image, the Compose and Git lines it would change, and for packages the package manager's simulation (removals flagged) and the services that would restart. The result is saved on the plan as dryRun.

        ``POST /api/vulnerabilities/plans/{id}/dry-run`` · requires operator or administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/vulnerabilities/plans/{id}/dry-run", {"id": id}), None, None)

    def request_approval_of_remediation_plan(self, id: str) -> Any:
        """Request approval of a remediation plan.

        With patching.approval.mode approvals: opens an approval of kind remediation in Approvals, in the policy's workspace (the default workspace when unset), answerable only by signed-in administrators who are members (of the policy's groups when set; not the requester with noSelfApproval), waiting expiresHours. Its description is the plan's summary and dry run. The plan is pending until it is answered: approved makes it reviewed, rejected rejected, expired draft again. 409 in review mode or when the plan is not a draft or rejected.

        ``POST /api/vulnerabilities/plans/{id}/approval`` · requires operator or administrator.
        """
        return self.call("POST", self._path("/api/vulnerabilities/plans/{id}/approval", {"id": id}), None, None)

    def list_findings_due_for_fix_check(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List findings due for a fix check.

        Open findings without a fix (no-fix, no-candidate, update-insufficient) whose recheck date has come, soonest first. With patching.autoCheck their servers are checked again automatically.

        ``GET /api/vulnerabilities/rechecks`` · requires any role.
        """
        return self.call("GET", "/api/vulnerabilities/rechecks", query, None)

    def delete_remediation_plan(self, id: str) -> Any:
        """Delete a remediation plan.

        Deletes an archived plan and its runs; 409 when the plan is not archived. Needs a step-up by default. The audit log keeps the plan's history (vulnerability.plan.delete, with its name and how many runs went). Also done by the policy's retention.planDeleteDays.

        ``DELETE /api/vulnerabilities/plans/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/vulnerabilities/plans/{id}", {"id": id}), None, None)

    def run_remediation_plan(self, id: str, body: Any) -> Any:
        """Run a remediation plan.

        Runs a reviewed plan: when now (202 Job; 409 outside the maintenance windows when they are required, unless the plan has an approved override; a request override or procedures other than the plan's is 409) or window (200 with the scheduled run, started when the next window opens). Each step needs a recent backup of its servers (backup gate), runs package upgrades through the agent (-os-updates), builds and redeploys, or a Procedure mapped to its step number, then checks the workloads are healthy, rolls images back when they are not, rescans and marks the findings that are gone verified. The first step is a canary; the rest run in batches and stop after the failure limit.

        ``POST /api/vulnerabilities/plans/{id}/runs`` · requires administrator.
        Body schema: ``RunRequest`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/vulnerabilities/plans/{id}/runs", {"id": id}), None, body)

    def list_remediation_runs(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List remediation runs.

        Newest first; plan filters by plan. Each run lists its steps with before and after evidence, backups, rollback conditions and results.

        ``GET /api/vulnerabilities/runs`` · requires any role.
        """
        return self.call("GET", "/api/vulnerabilities/runs", query, None)

    def read_remediation_run(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a remediation run.

        ``GET /api/vulnerabilities/runs/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/vulnerabilities/runs/{id}", {"id": id}), query, None)

    def cancel_scheduled_remediation_run(self, id: str) -> Any:
        """Cancel a scheduled remediation run.

        Only runs still waiting for their window; cancel a running one from its execution.

        ``DELETE /api/vulnerabilities/runs/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/vulnerabilities/runs/{id}", {"id": id}), None, None)

    def list_sent_reports(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List sent reports.

        Reports sent to the Alerters, newest first.

        ``GET /api/vulnerabilities/reports`` · requires any role.
        """
        return self.call("GET", "/api/vulnerabilities/reports", query, None)

    def read_report(self, kind: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a report.

        kind is summary, vulnerabilities, sboms, backups (operators and administrators) or remediation. format json (default), csv (the table) or md. Every report has evidence freshness (advisory database, KEV, EPSS, last scan per server), unresolved risk (open by priority, exploited, overdue, accepted, mitigated with residual risk, suppressed, exceptions expiring) and recovery readiness per server. Limited to the servers the user may see; audited.

        ``GET /api/vulnerabilities/reports/{kind}`` · requires any role.
        """
        return self.call("GET", self._path("/api/vulnerabilities/reports/{kind}", {"kind": kind}), query, None)

    def send_report_to_alerters(self, kind: str) -> Any:
        """Send a report to the Alerters.

        Delivers the report in Markdown as a vulnerability_report alert to the Alerters that select that type. The weekly summary is sent the same way when scheduled.

        ``POST /api/vulnerabilities/reports/{kind}/send`` · requires administrator.
        """
        return self.call("POST", self._path("/api/vulnerabilities/reports/{kind}/send", {"kind": kind}), None, None)

    def list_a_i_drafts(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List AI drafts.

        AI-written drafts, newest first (subject filters), with the evidence each was grounded in and its review.

        ``GET /api/vulnerabilities/drafts`` · requires operator or administrator.
        """
        return self.call("GET", "/api/vulnerabilities/drafts", query, None)

    def ask_for_a_i_draft(self, body: Any) -> Any:
        """Ask for an AI draft.

        kind weekly, triage (subject is a finding), update-risk or runbook (subject is a plan). Needs AI turned on with an API key in the policy, and access to every server. The evidence is built from findings, plans, coverage and readiness only, with credentials removed, and sent to the Claude API in a vulnerability.ai execution. Drafts are advice to review; nothing runs from them.

        ``POST /api/vulnerabilities/drafts`` · requires operator or administrator.
        Body schema: ``DraftRequest`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/vulnerabilities/drafts", None, body)

    def review_a_i_draft(self, id: str, body: Any) -> Any:
        """Review an AI draft.

        approve marks it reviewed; otherwise rejected. Audited.

        ``PUT /api/vulnerabilities/drafts/{id}/review`` · requires administrator.
        Body schema: ``DraftReview`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/vulnerabilities/drafts/{id}/review", {"id": id}), None, body)

    def compliance_overview(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Compliance overview.

        Effective and raw scores for the visible assets, per framework, server and project, with open findings by severity, drift counts, waivers expiring within 14 days, blocked admissions and the last scans. Scores are recomputed on the assets the caller may see.

        ``GET /api/compliance/overview`` · requires any role.
        """
        return self.call("GET", "/api/compliance/overview", query, None)

    def score_history(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Score history.

        Daily snapshots for scope (global, asset:<key>, environment:<id>, project:<name>) and framework, from–to (at most two years). Global and project history is for unrestricted readers only.

        ``GET /api/compliance/scores`` · requires any role.
        """
        return self.call("GET", "/api/compliance/scores", query, None)

    def compliance_of_one_asset(self, asset: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Compliance of one asset.

        asset is an inventory key (server:<id>, container:<env>/<name>, stack:<id>, cluster:<id>, k8s-object:<env>/<ns>/<kind>/<name>, endpoint:<host>:<port>). Latest scan per benchmark with results and evidence, open findings, drift and waivers.

        ``GET /api/compliance/assets/{asset}`` · requires any role.
        """
        return self.call("GET", self._path("/api/compliance/assets/{asset}", {"asset": asset}), query, None)

    def list_frameworks(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List frameworks.

        Built-in and imported frameworks with their controls.

        ``GET /api/compliance/frameworks`` · requires any role.
        """
        return self.call("GET", "/api/compliance/frameworks", query, None)

    def read_framework(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a framework.

        Each control's state over the visible assets (passing, supported, failing, manual, unknown), its checks and policies, pass and failure counts and manual evidence.

        ``GET /api/compliance/frameworks/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/compliance/frameworks/{id}", {"id": id}), query, None)

    def import_or_replace_custom_framework(self, id: str, body: Any) -> Any:
        """Import or replace a custom framework.

        Custom frameworks only; built-ins are read-only. Validates control IDs and mappings to existing checks.

        ``PUT /api/compliance/frameworks/{id}`` · requires administrator.
        Body schema: ``ComplianceFrameworkImport`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/compliance/frameworks/{id}", {"id": id}), None, body)

    def delete_custom_framework(self, id: str) -> Any:
        """Delete a custom framework.

        ``DELETE /api/compliance/frameworks/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/compliance/frameworks/{id}", {"id": id}), None, None)

    def record_evidence_for_manual_control(self, id: str, control: str, body: Any) -> Any:
        """Record evidence for a manual control.

        For organisational controls no check covers: evidence and an optional https link per period (2026, 2026-Q3, 2026-H2 or 2026-10). Audited.

        ``PUT /api/compliance/frameworks/{id}/controls/{control}/evidence`` · requires operator or administrator.
        Body schema: ``ComplianceEvidence`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/compliance/frameworks/{id}/controls/{control}/evidence", {"id": id, "control": control}), None, body)

    def list_checks(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List checks.

        Built-in, tool and drift checks with their CEL, facts, fix and mappings; filter by source, asset, framework and control.

        ``GET /api/compliance/checks`` · requires any role.
        """
        return self.call("GET", "/api/compliance/checks", query, None)

    def list_benchmarks(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List benchmarks.

        ``GET /api/compliance/benchmarks`` · requires any role.
        """
        return self.call("GET", "/api/compliance/benchmarks", query, None)

    def list_benchmark_assignments(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List benchmark assignments.

        ``GET /api/compliance/assignments`` · requires any role.
        """
        return self.call("GET", "/api/compliance/assignments", query, None)

    def assign_benchmark(self, body: Any) -> Any:
        """Assign a benchmark.

        A benchmark on a selector of assets (kinds, environments, groups, tags, projects, assets) with params and a schedule (hourly, daily, weekly or manual). kube-bench, Lynis and OpenSCAP need step-up.

        ``POST /api/compliance/assignments`` · requires administrator.
        Body schema: ``ComplianceAssignmentInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/compliance/assignments", None, body)

    def change_assignment(self, id: str, body: Any) -> Any:
        """Change an assignment.

        Version-checked.

        ``PUT /api/compliance/assignments/{id}`` · requires administrator.
        Body schema: ``ComplianceAssignmentInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/compliance/assignments/{id}", {"id": id}), None, body)

    def remove_assignment(self, id: str) -> Any:
        """Remove an assignment.

        Results and findings stay until they age out or resolve.

        ``DELETE /api/compliance/assignments/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/compliance/assignments/{id}", {"id": id}), None, None)

    def scan_now(self, body: Any) -> Any:
        """Scan now.

        {asset | assignmentId, benchmarks?, checks?}; execution compliance.scan. Servers waiting for approval are refused (409). Tool benchmarks are for administrators.

        ``POST /api/compliance/scans`` · requires operator or administrator.
        Body schema: ``ComplianceScanRequest`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/compliance/scans", None, body)

    def list_scans(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List scans.

        Newest first; asset, assignment and status filters (limit 1–500).

        ``GET /api/compliance/scans`` · requires any role.
        """
        return self.call("GET", "/api/compliance/scans", query, None)

    def read_scan(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a scan.

        With its results and evidence.

        ``GET /api/compliance/scans/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/compliance/scans/{id}", {"id": id}), query, None)

    def download_scan_s_raw_tool_report(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Download a scan's raw tool report.

        OpenSCAP ARF, Lynis report or kube-bench JSON, unsealed for the download; audited.

        ``GET /api/compliance/scans/{id}/raw`` · requires administrator.
        """
        return self.call("GET", self._path("/api/compliance/scans/{id}/raw", {"id": id}), query, None)

    def list_findings_2(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List findings.

        Filter by state (open by default, all, resolved, waived, muted), severity, source, check, asset, key, environment, framework and control, q; limit 1–500 and offset.

        ``GET /api/compliance/findings`` · requires any role.
        """
        return self.call("GET", "/api/compliance/findings", query, None)

    def read_finding_2(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a finding.

        With evidence, history, mapped controls, the fix, the waiver and the compliance alert.

        ``GET /api/compliance/findings/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/compliance/findings/{id}", {"id": id}), query, None)

    def list_policies(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List policies.

        Compliance policies and, read-only, Fleets governance policies as sources (origin fleets), with open finding counts.

        ``GET /api/compliance/policies`` · requires any role.
        """
        return self.call("GET", "/api/compliance/policies", query, None)

    def create_policy(self, body: Any) -> Any:
        """Create a policy.

        CEL compiled and run on a sample input of every subject; 400 with positions on errors. A template fills what is empty. Administrators write instance policies; workspace administrators their workspace's flow, action and promotion policies. Step-up when admission is enforce or approve.

        ``POST /api/compliance/policies`` · requires operator or administrator.
        Body schema: ``CompliancePolicyInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/compliance/policies", None, body)

    def list_policy_templates(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List policy templates.

        The design's examples and one template per Fleets and Kubernetes rule.

        ``GET /api/compliance/policies/templates`` · requires any role.
        """
        return self.call("GET", "/api/compliance/policies/templates", query, None)

    def test_policy(self, body: Any) -> Any:
        """Test a policy.

        Evaluates draft CEL against a pasted input, Compose file or manifest, or (inventory=true) every visible asset of the subject. Changes nothing.

        ``POST /api/compliance/policies/test`` · requires operator or administrator.
        Body schema: ``CompliancePolicyTest`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/compliance/policies/test", None, body)

    def convert_fleets_policy(self, body: Any) -> Any:
        """Convert a Fleets policy.

        The equivalent CEL policies and a side-by-side check on current stacks; apply=true creates them and switches the Fleets policy to report only (refused, 409, when they disagree).

        ``POST /api/compliance/policies/convert`` · requires administrator.
        Body schema: ``CompliancePolicyConvert`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/compliance/policies/convert", None, body)

    def read_policy(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a policy.

        With its versions and open finding count.

        ``GET /api/compliance/policies/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/compliance/policies/{id}", {"id": id}), query, None)

    def change_policy(self, id: str, body: Any) -> Any:
        """Change a policy.

        Version-checked; refused for policies a Resource Sync owns. Step-up when admission is enforce or approve.

        ``PUT /api/compliance/policies/{id}`` · requires operator or administrator.
        Body schema: ``CompliancePolicyInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/compliance/policies/{id}", {"id": id}), None, body)

    def delete_policy(self, id: str) -> Any:
        """Delete a policy.

        Its findings resolve. Step-up.

        ``DELETE /api/compliance/policies/{id}`` · requires operator or administrator.
        """
        return self.call("DELETE", self._path("/api/compliance/policies/{id}", {"id": id}), None, None)

    def list_admission_decisions(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List admission decisions.

        Newest first (limit 1–500), outcome filter: hook, server, subject, content digest, outcome, breaches, waivers, approval and approval validity (24 hours, that server only).

        ``GET /api/compliance/admissions`` · requires any role.
        """
        return self.call("GET", "/api/compliance/admissions", query, None)

    def list_waivers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List waivers.

        With owner (and whether still active), expiry and status; vulnerability exceptions are included read-only (source vulnerabilities).

        ``GET /api/compliance/waivers`` · requires any role.
        """
        return self.call("GET", "/api/compliance/waivers", query, None)

    def request_waiver(self, body: Any) -> Any:
        """Request a waiver.

        Reason, kind, owner and expiry are required; at most 365 days, 90 for critical findings. High and critical waivers wait for an approval. Admission waivers are for administrators.

        ``POST /api/compliance/waivers`` · requires operator or administrator.
        Body schema: ``ComplianceWaiverInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/compliance/waivers", None, body)

    def renew_waiver(self, id: str, body: Any) -> Any:
        """Renew a waiver.

        A new waiver linked to the old one, which ends when the new one is active.

        ``POST /api/compliance/waivers/{id}/renew`` · requires operator or administrator.
        Body schema: ``ComplianceWaiverInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/compliance/waivers/{id}/renew", {"id": id}), None, body)

    def approve_or_reject_waiver(self, id: str, body: Any) -> Any:
        """Approve or reject a waiver.

        For pending waivers; not by the requester. Under separation of duties it needs the Compliance approval right.

        ``POST /api/compliance/waivers/{id}/decision`` · requires administrator.
        Body schema: ``ComplianceWaiverDecision`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/compliance/waivers/{id}/decision", {"id": id}), None, body)

    def revoke_waiver(self, id: str) -> Any:
        """Revoke a waiver.

        Administrators and the owner revoke; the requester withdraws a pending request. Covered findings reopen.

        ``DELETE /api/compliance/waivers/{id}`` · requires operator or administrator.
        """
        return self.call("DELETE", self._path("/api/compliance/waivers/{id}", {"id": id}), None, None)

    def list_drift(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List drift.

        Filter by asset, detector and state (open, resolved, all). Diffs are redacted.

        ``GET /api/compliance/drift`` · requires any role.
        """
        return self.call("GET", "/api/compliance/drift", query, None)

    def check_for_drift_now(self, body: Any) -> Any:
        """Check for drift now.

        {asset?, detector?}; execution compliance.drift. Everything needs unrestricted access.

        ``POST /api/compliance/drift/check`` · requires operator or administrator.
        Body schema: ``ComplianceDriftCheck`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/compliance/drift/check", None, body)

    def list_host_baselines(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List host baselines.

        ``GET /api/compliance/baselines`` · requires any role.
        """
        return self.call("GET", "/api/compliance/baselines", query, None)

    def create_baseline(self, body: Any) -> Any:
        """Create a baseline.

        From a server's latest facts (scan it first); pending until an administrator approves it.

        ``POST /api/compliance/baselines`` · requires operator or administrator.
        Body schema: ``ComplianceBaselineInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/compliance/baselines", None, body)

    def approve_baseline(self, id: str) -> Any:
        """Approve a baseline.

        Not by its creator under separation of duties.

        ``POST /api/compliance/baselines/{id}/approve`` · requires administrator.
        """
        return self.call("POST", self._path("/api/compliance/baselines/{id}/approve", {"id": id}), None, None)

    def accept_drift_into_baseline(self, id: str, body: Any) -> Any:
        """Accept drift into a baseline.

        {drift: [ids]}; a new version, pending approval unless an administrator accepts without separation of duties.

        ``POST /api/compliance/baselines/{id}/accept`` · requires operator or administrator.
        Body schema: ``ComplianceBaselineAccept`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/compliance/baselines/{id}/accept", {"id": id}), None, body)

    def delete_baseline(self, id: str) -> Any:
        """Delete a baseline.

        Step-up.

        ``DELETE /api/compliance/baselines/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/compliance/baselines/{id}", {"id": id}), None, None)

    def list_t_l_s_endpoints(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List TLS endpoints.

        Discovered (Core, HTTPS monitors, websites) and added endpoints with their latest posture and certificate days left.

        ``GET /api/compliance/endpoints`` · requires any role.
        """
        return self.call("GET", "/api/compliance/endpoints", query, None)

    def add_t_l_s_endpoint(self, body: Any) -> Any:
        """Add a TLS endpoint.

        host and port (443); internal (private addresses) needs an administrator.

        ``POST /api/compliance/endpoints`` · requires operator or administrator.
        Body schema: ``ComplianceEndpointInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/compliance/endpoints", None, body)

    def remove_added_endpoint(self, id: str) -> Any:
        """Remove an added endpoint.

        Discovered endpoints are excluded in the settings instead.

        ``DELETE /api/compliance/endpoints/{id}`` · requires operator or administrator.
        """
        return self.call("DELETE", self._path("/api/compliance/endpoints/{id}", {"id": id}), None, None)

    def build_remediation_plan(self, body: Any) -> Any:
        """Build a remediation plan.

        {findings} or a filter (severity, check, asset); one step per asset and fix binding: a Procedure, an Action, a reconcile action, adopting into a baseline, or by hand.

        ``POST /api/compliance/plans`` · requires operator or administrator.
        Body schema: ``CompliancePlanInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/compliance/plans", None, body)

    def list_remediation_plans_2(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List remediation plans.

        ``GET /api/compliance/plans`` · requires any role.
        """
        return self.call("GET", "/api/compliance/plans", query, None)

    def read_remediation_plan_2(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a remediation plan.

        stale is set when a scan changed its findings since it was built.

        ``GET /api/compliance/plans/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/compliance/plans/{id}", {"id": id}), query, None)

    def dry_run_plan(self, id: str) -> Any:
        """Dry-run a plan.

        Execution compliance.dryrun; the result is saved on the plan.

        ``POST /api/compliance/plans/{id}/dry-run`` · requires operator or administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/compliance/plans/{id}/dry-run", {"id": id}), None, None)

    def request_approval_for_plan(self, id: str) -> Any:
        """Request approval for a plan.

        409 when it is not a draft or rejected.

        ``POST /api/compliance/plans/{id}/approval`` · requires operator or administrator.
        """
        return self.call("POST", self._path("/api/compliance/plans/{id}/approval", {"id": id}), None, None)

    def run_approved_plan(self, id: str, body: Any) -> Any:
        """Run an approved plan.

        {when: now|window}. Step-up; under separation of duties the Compliance remediation right. Stale steps are skipped; each step is verified by a targeted rescan.

        ``POST /api/compliance/plans/{id}/run`` · requires administrator.
        Body schema: ``CompliancePlanRun`` in the OpenAPI contract.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", self._path("/api/compliance/plans/{id}/run", {"id": id}), None, body)

    def delete_plan(self, id: str) -> Any:
        """Delete a plan.

        Refused while it runs.

        ``DELETE /api/compliance/plans/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/compliance/plans/{id}", {"id": id}), None, None)

    def list_generated_reports(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List generated reports.

        The caller's own, or every report for administrators: kind, format, parameters, SHA-256 and size.

        ``GET /api/compliance/reports`` · requires any role.
        """
        return self.call("GET", "/api/compliance/reports", query, None)

    def download_compliance_report(self, kind: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Download a compliance report.

        kind framework|asset|waivers|drift|admissions|executive; format pdf|csv|json; framework, asset, from, to. Generated as the caller; CSV is a ZIP for several tables. The file's SHA-256 is recorded (X-WMI-Report-SHA256) and the download audited.

        ``GET /api/compliance/reports/{kind}`` · requires any role.
        """
        return self.call("GET", self._path("/api/compliance/reports/{kind}", {"kind": kind}), query, None)

    def read_compliance_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read compliance settings.

        ``GET /api/compliance/settings`` · requires any role.
        """
        return self.call("GET", "/api/compliance/settings", query, None)

    def change_compliance_settings(self, body: Any) -> Any:
        """Change compliance settings.

        Version-checked. Step-up.

        ``PUT /api/compliance/settings`` · requires administrator.
        Body schema: ``ComplianceSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/compliance/settings", None, body)

    def list_alert_deliveries(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List alert deliveries.

        state unsent (default: pending, failed and exhausted), pending, failed (retrying with exponential backoff from 30 seconds, doubling up to an hour), exhausted (all 8 attempts failed) or sent; newest 200, with the count of each unsent state.

        ``GET /api/alert-deliveries`` · requires administrator.
        """
        return self.call("GET", "/api/alert-deliveries", query, None)

    def retry_alert_delivery(self, id: str) -> Any:
        """Retry an alert delivery.

        A failed or exhausted delivery is sent again now with a fresh set of attempts; 409 otherwise.

        ``POST /api/alert-deliveries/{id}/retry`` · requires administrator.
        """
        return self.call("POST", self._path("/api/alert-deliveries/{id}/retry", {"id": id}), None, None)

    def read_your_notification_inbox(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read your notification inbox.

        Your notifications, newest first, with the unread count: alerts opened or resolved, and Notifications events routes sent you (event, with eventId, link and context, where it came from). tab all (the default: not archived or snoozed), unread or archived; unread=true is the old name for tab=unread; limit 0–200 (default 30). Alerts about a server or resource you cannot read are left out, and so are notifications below critical from sections you do not see (GET /api/me/sections).

        ``GET /api/notifications`` · requires any role.
        """
        return self.call("GET", "/api/notifications", query, None)

    def mark_notification_unread(self, id: str) -> Any:
        """Mark a notification unread.

        Yours only; 404 otherwise.

        ``POST /api/notifications/{id}/unread`` · requires any role.
        """
        return self.call("POST", self._path("/api/notifications/{id}/unread", {"id": id}), None, None)

    def archive_notification(self, id: str) -> Any:
        """Archive a notification.

        It moves to the archived tab, read. Nothing is deleted. Yours only.

        ``POST /api/notifications/{id}/archive`` · requires any role.
        """
        return self.call("POST", self._path("/api/notifications/{id}/archive", {"id": id}), None, None)

    def unarchive_notification(self, id: str) -> Any:
        """Unarchive a notification.

        Yours only.

        ``POST /api/notifications/{id}/unarchive`` · requires any role.
        """
        return self.call("POST", self._path("/api/notifications/{id}/unarchive", {"id": id}), None, None)

    def snooze_notification(self, id: str, body: Any) -> Any:
        """Snooze a notification.

        minutes 1–10080 (default 60): it leaves the list and comes back unread. Yours only.

        ``POST /api/notifications/{id}/snooze`` · requires any role.
        Body schema: ``InboxSnooze`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/notifications/{id}/snooze", {"id": id}), None, body)

    def mark_notification_read(self, id: str) -> Any:
        """Mark a notification read.

        Yours only; 404 otherwise.

        ``POST /api/notifications/{id}/read`` · requires any role.
        """
        return self.call("POST", self._path("/api/notifications/{id}/read", {"id": id}), None, None)

    def mark_all_your_notifications_read(self) -> Any:
        """Mark all your notifications read.

        ``POST /api/notifications/read`` · requires any role.
        """
        return self.call("POST", "/api/notifications/read", None, None)

    def read_your_notification_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read your notification settings.

        minLevel (default warning) and types (empty: every type) of the alerts that reach your inbox. Kept in your notification preferences: the default's minimum level, and the alert types whose rows hold the inbox.

        ``GET /api/notifications/settings`` · requires any role.
        """
        return self.call("GET", "/api/notifications/settings", query, None)

    def save_your_notification_settings(self, body: Any) -> Any:
        """Save your notification settings.

        minLevel info, warning or critical; types from the alert types. Saved as your default preference's minimum level; types move the inbox from the default to one row per alert type (alert.<type>).

        ``PUT /api/notifications/settings`` · requires any role.
        Body schema: ``InboxSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/notifications/settings", None, body)

    def read_your_notification_preferences(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read your notification preferences.

        As a subscriber's preferences, with subscriberId, reachable (the formats you have a verified contact method for; the inbox always) and requiredRoutes (enabled routes that send to people as Required).

        ``GET /api/me/notify/preferences`` · requires any role.
        """
        return self.call("GET", "/api/me/notify/preferences", query, None)

    def save_your_notification_preferences(self, body: Any) -> Any:
        """Save your notification preferences.

        Replaces the default, the event type rows (up to 100) and quiet hours, as for a subscriber's preferences. The mute is kept; set it with /api/me/notify/mute. Audited.

        ``PUT /api/me/notify/preferences`` · requires any role.
        Body schema: ``NotifyPreferences`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/me/notify/preferences", None, body)

    def mute_your_notifications(self, body: Any) -> Any:
        """Mute your notifications.

        until: a time within 31 days, or null to unmute. Muting suppresses everything but Required routes; muted notifications are not sent later. Applies at once. Audited.

        ``PUT /api/me/notify/mute`` · requires any role.
        Body schema: ``NotifyMute`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/me/notify/mute", None, body)

    def read_notifications_overview(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Notifications overview.

        Events in the last 24 hours by severity, source and event type counts, and the 10 newest events you may read. Also the Notifications reading right.

        ``GET /api/notify/overview`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/overview", query, None)

    def list_notification_add_ons(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List notification add-ons.

        Installed plugins that add to Notifications (plugin API 8), with what each adds (sources, providers, eventTypes, templates) and how many sources and Channels made from it are in use (Trash left out), and the Core add-ons that run a notification service (Apprise, ntfy) with their state: not-installed, pending, installing, installed, running or unhealthy. Also the Notifications reading right.

        ``GET /api/notify/add-ons`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/add-ons", query, None)

    def list_event_types(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List event types.

        Every event type routes and templates can select: WeManageIt's own (alert.<type>), plugins', and later sources'. Also the Notifications reading right.

        ``GET /api/notify/event-types`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/event-types", query, None)

    def list_notification_events(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List notification events.

        Newest first. type (exact, or a prefix glob such as gitlab.*), source (source ID), severity, limit 1–200 (default 50), before (continue from nextBefore; 0 ends) and digest (a digest's ID: the events it listed). counts gives, by event ID, how many routes ran for it, how many deliveries were sent, and state: digest (in a digest until until), waiting-ack (an incident a route opened waits for someone) or acknowledged. Events about servers and resources you cannot read are left out. Kept 30 days. Also the Notifications reading right.

        ``GET /api/notify/events`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/events", query, None)

    def read_notification_event(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a notification event.

        With its route runs (each decision in trace), its deliveries to Channels, and the enabled routes that do not take it with why (as the routes are now). 404 when it does not exist or is about a server or resource you cannot read. Also the Notifications reading right.

        ``GET /api/notify/events/{id}`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/events/{id}", {"id": id}), query, None)

    def list_source_presets(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List source presets.

        Generic Webhook, GitLab and Authentik, with the verification and mapping each fills in, the steps (guide) that connect the sender, and the event types (eventTypes) a source made from it adds to the catalog; then the sources installed plugins add (plugin API 8), keyed plugin:<plugin>:<source>, with plugin, pluginName, mode (webhook or poll), the settings a source of the kind asks for, the plugin's setup guide in Markdown (setup) and, when the plugin's verification or mapping cannot be used, problem. Also the Notifications reading right.

        ``GET /api/notify/source-presets`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/source-presets", query, None)

    def list_notification_sources(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List notification sources.

        WeManageIt's own source first, then webhook sources by name, each with events24h (events recorded in the last 24 hours); trash=true lists those in Trash. Secrets are never returned. Also the Notifications reading right.

        ``GET /api/notify/sources`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/sources", query, None)

    def create_webhook_source(self, body: Any) -> Any:
        """Create a webhook source.

        name (1–80); slug (2–63 of a-z, 0-9 and -; derived from the name when left out) names the endpoint /hooks/notify/{slug}. preset (generic, gitlab or authentik) fills in verification and mapping left out, and adds its event types to the catalog (origin source) unless they are there already. verification.method is hmac (header, prefix, encoding hex or base64; timestampHeader signs timestamp "." body within toleranceSeconds 30–3600, default 300), token (header), bearer, basic (username) or path (the secret ends the URL). deliveryHeader names a header whose repeats within 24 hours are answered without processing. mapping holds Go templates over .body, .headers (lowercase, - as _), .query and .source: type (required), title, body, severity, link, subjectKind, subjectId, subjectName, dedupKey, resolveWhen, dropWhen, fieldsFrom (such as body.fields) and up to 30 fields. allowCidrs (up to 50), ratePerMin 1–6000 (default 60). secret (16–256 visible characters) or one is generated; it is returned once with the endpoint. A plugin's preset (plugin:<plugin>:<source>) takes its settings in settings, checked against the preset's; secret ones are sealed and never returned (secretSettings names those set). A poll source takes no requests and has no secret or endpoint: Core runs the plugin's poll handler on its interval and records the events it returns. Also the Notifications managing right. Audited.

        ``POST /api/notify/sources`` · requires administrator.
        Body schema: ``NotifySourceInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/notify/sources", None, body)

    def read_notification_source(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a notification source.

        Also the Notifications reading right.

        ``GET /api/notify/sources/{id}`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/sources/{id}", {"id": id}), query, None)

    def change_webhook_source(self, id: str, body: Any) -> Any:
        """Change a webhook source.

        As creating, with the current version (409 when it changed). verification and mapping left out are kept; preset and secret are ignored. A plugin source's settings change when sent (a secret left empty keeps the saved one), and only while its plugin is installed. WeManageIt's own source and sources in Trash cannot be changed. Also the Notifications managing right. Audited.

        ``PUT /api/notify/sources/{id}`` · requires administrator.
        Body schema: ``NotifySourceInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/notify/sources/{id}", {"id": id}), None, body)

    def move_webhook_source_to_trash(self, id: str) -> Any:
        """Move a webhook source to Trash.

        Its endpoint stops accepting requests; its events stay, and it keeps its slug until restored. Also the Notifications managing right. Audited.

        ``DELETE /api/notify/sources/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/notify/sources/{id}", {"id": id}), None, None)

    def restore_webhook_source_from_trash(self, id: str) -> Any:
        """Restore a webhook source from Trash.

        Also the Notifications managing right. Audited.

        ``POST /api/notify/sources/{id}/restore`` · requires administrator.
        """
        return self.call("POST", self._path("/api/notify/sources/{id}/restore", {"id": id}), None, None)

    def rotate_source_s_secret(self, id: str) -> Any:
        """Rotate a source's secret.

        Returns the new secret once. The previous one is still accepted for 24 hours (previousSecretUntil). Also the Notifications managing right. Audited.

        ``POST /api/notify/sources/{id}/rotate-secret`` · requires administrator.
        """
        return self.call("POST", self._path("/api/notify/sources/{id}/rotate-secret", {"id": id}), None, None)

    def list_source_s_captured_payloads(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a source's captured payloads.

        The latest 5 payloads it accepted, with values of secret-looking keys and headers masked. Also the Notifications reading right.

        ``GET /api/notify/sources/{id}/samples`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/sources/{id}/samples", {"id": id}), query, None)

    def list_source_s_rejected_requests(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a source's rejected requests.

        The latest 50: when, why and the sender's address, never the body. 10 within 15 minutes raise a notify_source warning alert, resolved by the next accepted request. Also the Notifications reading right.

        ``GET /api/notify/sources/{id}/rejects`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/sources/{id}/rejects", {"id": id}), query, None)

    def preview_source_s_mapping(self, id: str, body: Any) -> Any:
        """Preview a source's mapping.

        Maps a captured sample (sampleId) or a pasted JSON body (with optional headers) with the saved mapping, or with mapping to try one, without recording anything. Template errors come back in error. Also the Notifications managing right.

        ``POST /api/notify/sources/{id}/map-preview`` · requires administrator.
        Body schema: ``NotifyMapPreviewInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/notify/sources/{id}/map-preview", {"id": id}), None, body)

    def send_test_payload_through_source(self, id: str, body: Any) -> Any:
        """Send a test payload through a source.

        Maps a sample or pasted body with the saved mapping and records the event, as a delivery would: status accepted (eventId), dropped or failed (error). Also the Notifications managing right. Audited.

        ``POST /api/notify/sources/{id}/test`` · requires administrator.
        Body schema: ``NotifyMapPreviewInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/notify/sources/{id}/test", {"id": id}), None, body)

    def list_notification_routes(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List notification routes.

        In the order they are tried (priority, lowest first); trash=true lists those in Trash. Each carries sent7d (deliveries sent by its runs in the last 7 days) and channels (the name and kind of each Channel its Send steps name). Also the Notifications reading right.

        ``GET /api/notify/routes`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/routes", query, None)

    def create_notification_route(self, body: Any) -> Any:
        """Create a notification route.

        name (1–80); priority 1–10000 (last when left out); stop keeps later routes from taking what this one matched. match: types (event types or globs such as gitlab.pipeline.*), sources (source IDs), minLevel, actions (open, update, resolve, event), allow and block ({kind, id}: environment for the event's server, or the subject's kind) and filter (a template that must render true); empty lists select everything. Up to 20 steps, each {id, kind}: filter (expression), delay (seconds 5–86400, cancelIfResolved), throttle (limit 1–1000 per windowSeconds 60–86400, groupBy template), quiet_hours (timezone, days 0–6, start and end HH:MM, criticalOverrides default true), digest (one per route: windowSeconds 300, 900, 1800, 3600, 14400, 43200 or 86400, groupBy template, criticalOverrides default true lets critical events skip it, cancelIfResolved leaves out events resolved meanwhile, perSubscriber keeps it for Channels and gives each person their own digest; the steps after it run once with an event listing the events, which templates read as .events and .count), escalate (policyId, severity 1–4 or 0 for the event's level, title template, joinMinutes 0–1440 default 60 to join the open incident of the same group (groupBy), resolveWithEvent, waitForAck holds later steps until the incident is acknowledged), run_flow (flowId: a graph Flow with a Notification Event trigger, started with the event as its item, as whoever last saved it) or send (channels: up to 20 Channel IDs and audiences: up to 20 audience IDs, at least one of either; required sends to audiences past subscribers' minimum level and mute; subject and body, optional templates that replace any notification template for them). Templates read .type, .severity, .action, .title, .body, .link, .dedupKey, .subject, .fields and .source. Every matching route runs, on the leader, within seconds. Also the Notifications managing right. Audited.

        ``POST /api/notify/routes`` · requires administrator.
        Body schema: ``NotifyRouteInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/notify/routes", None, body)

    def order_notification_routes(self, body: Any) -> Any:
        """Order notification routes.

        ids in the order to try them: priorities become 10, 20, 30 and so on. Also the Notifications managing right. Audited.

        ``POST /api/notify/routes/order`` · requires administrator.
        Body schema: ``NotifyRouteOrder`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/notify/routes/order", None, body)

    def simulate_routes(self, body: Any) -> Any:
        """Simulate the routes.

        What every enabled route (or route, an unsaved one) would do with a recorded event (eventId) or a made-up one (event: type, severity, action, title, subject, fields, sourceId), without sending or recording anything: which match and why not, and each step's decision. Waits are noted and passed over. Also the Notifications reading right.

        ``POST /api/notify/routes/simulate`` · requires operator or administrator.
        Body schema: ``NotifySimulateInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/notify/routes/simulate", None, body)

    def read_notification_route(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a notification route.

        Also the Notifications reading right.

        ``GET /api/notify/routes/{id}`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/routes/{id}", {"id": id}), query, None)

    def change_notification_route(self, id: str, body: Any) -> Any:
        """Change a notification route.

        As creating, with the current version (409 when it changed); priority left out is kept. Runs waiting in it when it changes are cancelled when they resume. Also the Notifications managing right. Audited.

        ``PUT /api/notify/routes/{id}`` · requires administrator.
        Body schema: ``NotifyRouteInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/notify/routes/{id}", {"id": id}), None, body)

    def move_notification_route_to_trash(self, id: str) -> Any:
        """Move a notification route to Trash.

        It takes no new events; its waiting runs are cancelled when they resume. Also the Notifications managing right. Audited.

        ``DELETE /api/notify/routes/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/notify/routes/{id}", {"id": id}), None, None)

    def restore_notification_route_from_trash(self, id: str) -> Any:
        """Restore a notification route from Trash.

        It comes back disabled. Also the Notifications managing right. Audited.

        ``POST /api/notify/routes/{id}/restore`` · requires administrator.
        """
        return self.call("POST", self._path("/api/notify/routes/{id}/restore", {"id": id}), None, None)

    def simulate_notification_route(self, id: str, body: Any) -> Any:
        """Simulate a notification route.

        As simulating the routes, for this route (or route, its unsaved version) alone. Also the Notifications reading right.

        ``POST /api/notify/routes/{id}/simulate`` · requires operator or administrator.
        Body schema: ``NotifySimulateInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/notify/routes/{id}/simulate", {"id": id}), None, body)

    def list_notification_templates(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List notification templates.

        By event type and format; trash=true lists those in Trash. Also the Notifications reading right.

        ``GET /api/notify/templates`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/templates", query, None)

    def create_notification_template(self, body: Any) -> Any:
        """Create a notification template.

        eventType (an event type, or a glob such as alert.* or *), format (text, markdown, html, discord, slack, webhook or inbox), subject (up to 1000 characters) and body (up to 20000); at least one of them. Templates read what route templates read, plus .receivedAt, with the functions markdownEscape, severityIcon, ago, list and table. A route send uses the Send step's own text, else the template for the Channel's format (exact event type, then the most specific glob), else the text template the same way, else the standard text; a part left empty keeps the standard one. One live template per event type and format (409). Also the Notifications managing right. Audited.

        ``POST /api/notify/templates`` · requires administrator.
        Body schema: ``NotifyTemplateInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/notify/templates", None, body)

    def list_template_formats(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List template formats.

        Every format (text, markdown, html, discord, slack, webhook, inbox) with the Channels that receive it: their ID, name, kind and whether they are enabled. Also the Notifications reading right.

        ``GET /api/notify/templates/formats`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/templates/formats", query, None)

    def preview_notification_template(self, body: Any) -> Any:
        """Preview a notification template.

        What a Channel of the format would receive for a recorded event (eventId) or a made-up one (event): with a Send step's text (stepSubject, stepBody), the template being edited (subject, body), or else the saved template that applies or the standard text. Gives characters, SMS segments, warnings about provider limits, and the error when the template fails (the standard text is then shown, as it would be sent). Nothing is sent. Also the Notifications reading right.

        ``POST /api/notify/templates/preview`` · requires operator or administrator.
        Body schema: ``NotifyTemplatePreviewInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/notify/templates/preview", None, body)

    def read_notification_template(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a notification template.

        Also the Notifications reading right.

        ``GET /api/notify/templates/{id}`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/templates/{id}", {"id": id}), query, None)

    def change_notification_template(self, id: str, body: Any) -> Any:
        """Change a notification template.

        As creating, with the current version (409 when it changed). Also the Notifications managing right. Audited.

        ``PUT /api/notify/templates/{id}`` · requires administrator.
        Body schema: ``NotifyTemplateInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/notify/templates/{id}", {"id": id}), None, body)

    def move_notification_template_to_trash(self, id: str) -> Any:
        """Move a notification template to Trash.

        Channels receive the next template that applies, or the standard text. Also the Notifications managing right. Audited.

        ``DELETE /api/notify/templates/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/notify/templates/{id}", {"id": id}), None, None)

    def restore_notification_template_from_trash(self, id: str) -> Any:
        """Restore a notification template from Trash.

        409 while another live template has its event type and format. Also the Notifications managing right. Audited.

        ``POST /api/notify/templates/{id}/restore`` · requires administrator.
        """
        return self.call("POST", self._path("/api/notify/templates/{id}/restore", {"id": id}), None, None)

    def list_notification_subscribers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List notification subscribers.

        People (kind user, added automatically, named by username) and external subscribers (kind external: people without accounts, such as customers). kind filters; q searches names and references; trash=1 lists external subscribers in Trash. Also the Notifications reading right.

        ``GET /api/notify/subscribers`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/subscribers", query, None)

    def add_external_subscriber(self, body: Any) -> Any:
        """Add an external subscriber.

        name (1–80), reference (their ID elsewhere, up to 200), locale and timezone (IANA; used for quiet hours and daily digests). Also the Notifications managing right. Audited.

        ``POST /api/notify/subscribers`` · requires administrator.
        Body schema: ``NotifySubscriberInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/notify/subscribers", None, body)

    def read_notification_subscriber(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a notification subscriber.

        Also the Notifications reading right.

        ``GET /api/notify/subscribers/{id}`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/subscribers/{id}", {"id": id}), query, None)

    def change_external_subscriber(self, id: str, body: Any) -> Any:
        """Change an external subscriber.

        As adding, with the current version (409 when it changed). People keep their own details (409). Also the Notifications managing right. Audited.

        ``PUT /api/notify/subscribers/{id}`` · requires administrator.
        Body schema: ``NotifySubscriberInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/notify/subscribers/{id}", {"id": id}), None, body)

    def move_external_subscriber_to_trash(self, id: str) -> Any:
        """Move an external subscriber to Trash.

        Audiences and routes stop reaching them. Also the Notifications managing right. Audited.

        ``DELETE /api/notify/subscribers/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/notify/subscribers/{id}", {"id": id}), None, None)

    def restore_external_subscriber_from_trash(self, id: str) -> Any:
        """Restore an external subscriber from Trash.

        Also the Notifications managing right. Audited.

        ``POST /api/notify/subscribers/{id}/restore`` · requires administrator.
        """
        return self.call("POST", self._path("/api/notify/subscribers/{id}/restore", {"id": id}), None, None)

    def read_subscriber_s_preferences(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a subscriber's preferences.

        default (minLevel, formats among inbox, email, chat, push and sms, digest off, 15m, 1h or daily), types (the same for event types or globs, the most specific winning), quietHours and mutedUntil. Without saved preferences, people get warning and above by inbox, email, chat and push, and external subscribers everything by email, chat, push and SMS. Also the Notifications reading right.

        ``GET /api/notify/subscribers/{id}/preferences`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/subscribers/{id}/preferences", {"id": id}), query, None)

    def set_external_subscriber_s_preferences(self, id: str, body: Any) -> Any:
        """Set an external subscriber's preferences.

        Replaces them. Up to 100 types; quietHours: timezone, days 0–6 (0 Sunday), start and end HH:MM (end before start crosses midnight). Critical events pass quiet hours and digests; Required Send steps pass the minimum level and the mute. People set their own (409). Also the Notifications managing right. Audited.

        ``PUT /api/notify/subscribers/{id}/preferences`` · requires administrator.
        Body schema: ``NotifyPreferences`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/notify/subscribers/{id}/preferences", {"id": id}), None, body)

    def list_external_subscriber_s_contact_methods(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List an external subscriber's contact methods.

        As /api/me/contact-methods: kinds, labels, hints and verification, never destinations. Also the Notifications reading right.

        ``GET /api/notify/subscribers/{id}/contact-methods`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/subscribers/{id}/contact-methods", {"id": id}), query, None)

    def add_external_subscriber_s_contact_method(self, id: str, body: Any) -> Any:
        """Add an external subscriber's contact method.

        As /api/me/contact-methods. Email and SMS are verified with a code sent to the address itself, which the subscriber passes on. Also the Notifications managing right. Audited.

        ``POST /api/notify/subscribers/{id}/contact-methods`` · requires administrator.
        Body schema: ``ContactMethodInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/notify/subscribers/{id}/contact-methods", {"id": id}), None, body)

    def change_external_subscriber_s_contact_method(self, id: str, cid: str, body: Any) -> Any:
        """Change an external subscriber's contact method.

        Current version required; a changed destination needs verifying again. Also the Notifications managing right. Audited.

        ``PUT /api/notify/subscribers/{id}/contact-methods/{cid}`` · requires administrator.
        Body schema: ``ContactMethodInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/notify/subscribers/{id}/contact-methods/{cid}", {"id": id, "cid": cid}), None, body)

    def remove_external_subscriber_s_contact_method(self, id: str, cid: str) -> Any:
        """Remove an external subscriber's contact method.

        Also the Notifications managing right. Audited.

        ``DELETE /api/notify/subscribers/{id}/contact-methods/{cid}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/notify/subscribers/{id}/contact-methods/{cid}", {"id": id, "cid": cid}), None, None)

    def verify_external_subscriber_s_contact_method(self, id: str, cid: str, body: Any) -> Any:
        """Verify an external subscriber's contact method.

        code from the test message. Also the Notifications managing right. Audited.

        ``POST /api/notify/subscribers/{id}/contact-methods/{cid}/verify`` · requires administrator.
        Body schema: ``VerifyInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/notify/subscribers/{id}/contact-methods/{cid}/verify", {"id": id, "cid": cid}), None, body)

    def test_external_subscriber_s_contact_method(self, id: str, cid: str) -> Any:
        """Test an external subscriber's contact method.

        Email and SMS get a verification code; other kinds are verified by a test that succeeds. At most 5 tests an hour. Also the Notifications managing right. Audited.

        ``POST /api/notify/subscribers/{id}/contact-methods/{cid}/test`` · requires administrator.
        """
        return self.call("POST", self._path("/api/notify/subscribers/{id}/contact-methods/{cid}/test", {"id": id, "cid": cid}), None, None)

    def summarize_notification_subscribers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Summarize notification subscribers.

        Subscriber ID to contacts (kinds of verified contact methods still sent to, never addresses), unsubscribed (count), quietHours (HH:MM–HH:MM or empty), mutedUntil, audiences reaching them now (such as List · Customers) and reachable (false for an external subscriber with no method still sent to). Also the Notifications reading right.

        ``GET /api/notify/subscriber-summaries`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/subscriber-summaries", query, None)

    def list_external_subscriber_s_unsubscribed_contact_methods(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List an external subscriber's unsubscribed contact methods.

        contactMethodId and at, for the methods the subscriber turned off from a message's Unsubscribe link. Also the Notifications reading right.

        ``GET /api/notify/subscribers/{id}/unsubscribes`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/subscribers/{id}/unsubscribes", {"id": id}), query, None)

    def resubscribe_external_subscriber_s_contact_method(self, id: str, cid: str) -> Any:
        """Resubscribe an external subscriber's contact method.

        Sends to the method again. 404 when it is not unsubscribed. Also the Notifications managing right. Audited.

        ``POST /api/notify/subscribers/{id}/unsubscribes/{cid}/undo`` · requires administrator.
        """
        return self.call("POST", self._path("/api/notify/subscribers/{id}/unsubscribes/{cid}/undo", {"id": id, "cid": cid}), None, None)

    def list_subscriber_s_deliveries(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List a subscriber's deliveries.

        The last 200 messages to the subscriber's contact methods, newest first: event, title, target (the method's label and kind), state, attempts and last error. Also the Notifications reading right.

        ``GET /api/notify/subscribers/{id}/deliveries`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/subscribers/{id}/deliveries", {"id": id}), query, None)

    def read_notifications_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Notifications settings.

        eventDays (7–90, default 30), messageDays (1–30, 7), deliveryDays (30–365, 90), digestSeconds (a new Digest step's window, 3600), dailyDigestAt (HH:MM in each subscriber's time zone, 08:00), sourceRatePerMin (a new source's limit, 60) and senderName (what external subscribers see; empty is WeManageIt). Also the Notifications reading right.

        ``GET /api/notify/settings`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/settings", query, None)

    def change_notifications_settings(self, body: Any) -> Any:
        """Change the Notifications settings.

        All fields, with the current version (0 before the first save; 409 when it changed). Retention applies at the next hourly prune. Also the Notifications managing right. Audited.

        ``PUT /api/notify/settings`` · requires administrator.
        Body schema: ``NotifySettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/notify/settings", None, body)

    def list_notification_audiences(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List notification audiences.

        trash=1 lists those in Trash; others carry reaches, how many subscribers they reach now. Also the Notifications reading right.

        ``GET /api/notify/audiences`` · requires operator or administrator.
        """
        return self.call("GET", "/api/notify/audiences", query, None)

    def create_notification_audience(self, body: Any) -> Any:
        """Create a notification audience.

        name (1–80), description, kind: list (members: up to 1000 subscriber IDs), group (ref.groupId: an IAM group's members), oncall (ref.scheduleId: whoever the schedule puts on call at the time) or resource (ref.resourceKind and ref.resourceId: people given a permission on that resource, directly or through a group, not through Everyone or every-resource grants). Also the Notifications managing right. Audited.

        ``POST /api/notify/audiences`` · requires administrator.
        Body schema: ``NotifyAudienceInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/notify/audiences", None, body)

    def read_notification_audience(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a notification audience.

        Also the Notifications reading right.

        ``GET /api/notify/audiences/{id}`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/audiences/{id}", {"id": id}), query, None)

    def change_notification_audience(self, id: str, body: Any) -> Any:
        """Change a notification audience.

        As creating, with the current version (409 when it changed). Also the Notifications managing right. Audited.

        ``PUT /api/notify/audiences/{id}`` · requires administrator.
        Body schema: ``NotifyAudienceInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/notify/audiences/{id}", {"id": id}), None, body)

    def move_notification_audience_to_trash(self, id: str) -> Any:
        """Move a notification audience to Trash.

        Send steps skip it, and say so in the trace. Also the Notifications managing right. Audited.

        ``DELETE /api/notify/audiences/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/notify/audiences/{id}", {"id": id}), None, None)

    def restore_notification_audience_from_trash(self, id: str) -> Any:
        """Restore a notification audience from Trash.

        Also the Notifications managing right. Audited.

        ``POST /api/notify/audiences/{id}/restore`` · requires administrator.
        """
        return self.call("POST", self._path("/api/notify/audiences/{id}/restore", {"id": id}), None, None)

    def who_notification_audience_reaches(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Who a notification audience reaches.

        The subscribers it reaches now: active people and external subscribers not in Trash. Also the Notifications reading right.

        ``GET /api/notify/audiences/{id}/resolve`` · requires operator or administrator.
        """
        return self.call("GET", self._path("/api/notify/audiences/{id}/resolve", {"id": id}), query, None)

    def cancel_route_run(self, id: str) -> Any:
        """Cancel a route run.

        Stops a run that is waiting; deliveries it already queued still go out. 409 when it has finished. Also the Notifications retry right. Audited.

        ``POST /api/notify/runs/{id}/cancel`` · requires operator or administrator.
        """
        return self.call("POST", self._path("/api/notify/runs/{id}/cancel", {"id": id}), None, None)

    def list_alerts(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List alerts.

        Open alerts first, then the most recent, with their deliveries. state=open returns only open alerts; limit 1–1000 (default 200). Image updates are one-time events recorded as already resolved. Alerts below critical from sections you do not see are left out unless include=hidden.

        ``GET /api/alerts`` · requires any role.
        """
        return self.call("GET", "/api/alerts", query, None)

    def read_instance_health(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read instance health.

        Critical failures of Core and its workers as this Core last checked them (every 30 seconds): the database pool, the execution dispatcher, the data volume, each worker group, and tags no pool runs; with the open Instance health alerts, whether the caller acknowledged each and who did.

        ``GET /api/health/instance`` · requires administrator.
        """
        return self.call("GET", "/api/health/instance", query, None)

    def acknowledge_instance_health_alert(self, id: str) -> Any:
        """Acknowledge an instance health alert.

        Hides an open Instance health alert from the caller's banner. It stays open, and in Alerts, until its condition clears. 404 when it is resolved or not an Instance health alert. Audited.

        ``POST /api/health/instance/alerts/{id}/acknowledge`` · requires administrator.
        """
        return self.call("POST", self._path("/api/health/instance/alerts/{id}/acknowledge", {"id": id}), None, None)

    def resolve_alert(self, id: str) -> Any:
        """Resolve an alert.

        Closes an open alert and notifies Alerters that send resolutions. A condition that persists opens a new alert at the next check.

        ``POST /api/alerts/{id}/resolve`` · requires operator or administrator.
        """
        return self.call("POST", self._path("/api/alerts/{id}/resolve", {"id": id}), None, None)

    def send_flow_alert(self, body: Any) -> Any:
        """Send a Flow alert.

        For the Flows Send Alert node. mode notify (sent once, recorded as resolved), raise (open until a resolve with the same key) or resolve. key is kept under flow: (up to 400 characters), so Flows resolve only alerts Flows raised. level info, warning (default) or critical; title (1–200) unless resolving; message (Markdown, under 10000); details (up to 50); alerters (IDs or names of enabled Alerters) deliver it instead of the routing rules. The type is flow. Audited.

        ``POST /api/alerts/send`` · requires administrator.
        Body schema: ``AlertSend`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/alerts/send", None, body)

    def list_incidents_2(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List incidents.

        state open (default), resolved or all; severity 1–4; asset; team; mine=true (you are a responder or were paged); q (title or number); from and to (RFC 3339); before (a number, the cursor) and limit (1–200, default 50). Only incidents you may read: every resource they name must be readable to you, unless you are a responder or on the owning team.

        ``GET /api/incidents`` · requires any role.
        """
        return self.call("GET", "/api/incidents", query, None)

    def open_incident_2(self, body: Any) -> Any:
        """Open an incident.

        title (1–200), severity 1–4, optional summary (Markdown), resources ([{kind,id}], each readable to you), assetIds, escalationPolicyId (pages at once), responders ([{userId,role}]). source is manual.

        ``POST /api/incidents`` · requires operator or administrator.
        Body schema: ``IncidentInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/incidents", None, body)

    def read_incident_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read incident settings.

        ``GET /api/incidents/settings`` · requires administrator.
        """
        return self.call("GET", "/api/incidents/settings", query, None)

    def save_incident_settings(self, body: Any) -> Any:
        """Save incident settings.

        groupMinutes and reopenMinutes 0–1440, linkHours 1–168, retentionDays 90–3650 (default 730), timelineAuditDetails. Current version required.

        ``PUT /api/incidents/settings`` · requires administrator.
        Body schema: ``IncidentSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/incidents/settings", None, body)

    def read_incident(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an incident.

        id is the UUID or the number (INC-142 or 142). Includes responders, resources, runbooks, the pages summary and can (acknowledge, resolve, edit, note, merge, review, manage). 404 when you may not read it.

        ``GET /api/incidents/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/incidents/{id}", {"id": id}), query, None)

    def change_incident(self, id: str, body: Any) -> Any:
        """Change an incident.

        Responders, operators, team managers and Incident management. title, summary, severity, urgency, assetIds, escalationPolicyId. Current version required; 409 when it changed.

        ``PATCH /api/incidents/{id}`` · requires any role.
        Body schema: ``IncidentPatch`` in the OpenAPI contract.
        """
        return self.call("PATCH", self._path("/api/incidents/{id}", {"id": id}), None, body)

    def acknowledge_incident(self, id: str, body: Any) -> Any:
        """Acknowledge an incident.

        Stops escalation and cancels scheduled pages. Responders, people paged for it, operators. 409 when resolved.

        ``POST /api/incidents/{id}/acknowledge`` · requires any role.
        Body schema: ``IncidentTransition`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/acknowledge", {"id": id}), None, body)

    def mark_incident_investigating(self, id: str, body: Any) -> Any:
        """Mark an incident investigating.

        ``POST /api/incidents/{id}/investigate`` · requires any role.
        Body schema: ``IncidentTransition`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/investigate", {"id": id}), None, body)

    def mark_incident_mitigated(self, id: str, body: Any) -> Any:
        """Mark an incident mitigated.

        Impact has stopped; the cause may remain.

        ``POST /api/incidents/{id}/mitigate`` · requires any role.
        Body schema: ``IncidentTransition`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/mitigate", {"id": id}), None, body)

    def resolve_incident(self, id: str, body: Any) -> Any:
        """Resolve an incident.

        Cancels pending pages, notifies channels, and opens a draft review for SEV1–2.

        ``POST /api/incidents/{id}/resolve`` · requires any role.
        Body schema: ``IncidentTransition`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/resolve", {"id": id}), None, body)

    def reopen_incident(self, id: str, body: Any) -> Any:
        """Reopen an incident.

        Within 7 days of resolving. Escalation restarts at step 0.

        ``POST /api/incidents/{id}/reopen`` · requires any role.
        Body schema: ``IncidentTransition`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/reopen", {"id": id}), None, body)

    def add_responder(self, id: str, body: Any) -> Any:
        """Add a responder.

        userId, role commander, responder or subscriber; page=true pages them by their high-urgency rules. 422 when the person cannot read what the incident names.

        ``POST /api/incidents/{id}/responders`` · requires any role.
        Body schema: ``ResponderInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/responders", {"id": id}), None, body)

    def remove_responder(self, id: str, user: str) -> Any:
        """Remove a responder.

        ``DELETE /api/incidents/{id}/responders/{user}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/incidents/{id}/responders/{user}", {"id": id, "user": user}), None, None)

    def add_note(self, id: str, body: Any) -> Any:
        """Add a note.

        body Markdown (1–20,000), pinned optional.

        ``POST /api/incidents/{id}/notes`` · requires any role.
        Body schema: ``NoteInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/notes", {"id": id}), None, body)

    def edit_note(self, id: str, event: str, body: Any) -> Any:
        """Edit a note.

        Author only, within 24 hours.

        ``PATCH /api/incidents/{id}/notes/{event}`` · requires any role.
        Body schema: ``NoteInput`` in the OpenAPI contract.
        """
        return self.call("PATCH", self._path("/api/incidents/{id}/notes/{event}", {"id": id, "event": event}), None, body)

    def delete_note(self, id: str, event: str) -> Any:
        """Delete a note.

        Author or Incident management; leaves a tombstone on the timeline.

        ``DELETE /api/incidents/{id}/notes/{event}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/incidents/{id}/notes/{event}", {"id": id, "event": event}), None, None)

    def pin_timeline_event(self, id: str, event: str, body: Any) -> Any:
        """Pin a timeline event.

        pinned true or false. Pinned events seed the review.

        ``POST /api/incidents/{id}/events/{event}/pin`` · requires any role.
        Body schema: ``PinInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/events/{event}/pin", {"id": id, "event": event}), None, body)

    def read_incident_s_timeline(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an incident's timeline.

        Newest first, at most 200; before (RFC 3339, the cursor); sources (events, signals, executions, changes, uptime, drift, services). Each related entry is filtered by your access to it; change details need the Auditing right.

        ``GET /api/incidents/{id}/timeline`` · requires any role.
        """
        return self.call("GET", self._path("/api/incidents/{id}/timeline", {"id": id}), query, None)

    def merge_incident_into_another(self, id: str, body: Any) -> Any:
        """Merge an incident into another.

        into is the incident that remains; both must be readable and open. Signals, resources and responders move; this one resolves as merged. Operators, team managers and Incident management.

        ``POST /api/incidents/{id}/merge`` · requires any role.
        Body schema: ``MergeInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/merge", {"id": id}), None, body)

    def attach_alert(self, id: str, body: Any) -> Any:
        """Attach an alert.

        alertId; an alert belongs to one incident (409 when it is attached elsewhere).

        ``POST /api/incidents/{id}/signals`` · requires any role.
        Body schema: ``SignalInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/signals", {"id": id}), None, body)

    def detach_signal(self, id: str, signal: str) -> Any:
        """Detach a signal.

        ``DELETE /api/incidents/{id}/signals/{signal}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/incidents/{id}/signals/{signal}", {"id": id, "signal": signal}), None, None)

    def list_incident_rules(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List incident rules.

        In evaluation order. Also the Incident management right.

        ``GET /api/incident-rules`` · requires administrator.
        """
        return self.call("GET", "/api/incident-rules", query, None)

    def create_incident_rule(self, body: Any) -> Any:
        """Create an incident rule.

        source alert, execution, vulnerability, event or compliance; conditions (types, minLevel, environments, stacks, monitors, monitorTags, assets, projects, stages, owners, labelMatchers [{label, op =|!=|=~|!~, value}], workspace, items, folders, tags, minCvss, kev, fixAvailable, integrations, minSeverity, sourceMatches, detailEquals); action incident, suppress or ignore; severity, assetId, escalationPolicyId, groupKey and title (placeholders such as {{.Title}} and {{.Details.name}}), groupMinutes, autoResolve, stop.

        ``POST /api/incident-rules`` · requires administrator.
        Body schema: ``IncidentRule`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/incident-rules", None, body)

    def update_incident_rule(self, id: str, body: Any) -> Any:
        """Update an incident rule.

        Current version required.

        ``PUT /api/incident-rules/{id}`` · requires administrator.
        Body schema: ``IncidentRule`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/incident-rules/{id}", {"id": id}), None, body)

    def delete_incident_rule(self, id: str, body: Any) -> Any:
        """Delete an incident rule.

        Open incidents it made stay.

        ``DELETE /api/incident-rules/{id}`` · requires administrator.
        Body schema: ``Version`` in the OpenAPI contract.
        """
        return self.call("DELETE", self._path("/api/incident-rules/{id}", {"id": id}), None, body)

    def reorder_incident_rules(self, body: Any) -> Any:
        """Reorder incident rules.

        Every rule's ID, in the new order.

        ``POST /api/incident-rules/reorder`` · requires administrator.
        Body schema: ``IDList`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/incident-rules/reorder", None, body)

    def test_incident_rules(self, body: Any) -> Any:
        """Test incident rules.

        alertId or a sample signal (source, type, level, title, details); returns the matching rule, the incident it would open or join, its severity and policy. Nothing is changed or sent.

        ``POST /api/incident-rules/test`` · requires administrator.
        Body schema: ``RuleTest`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/incident-rules/test", None, body)

    def list_a_p_i_key_scopes(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List API key scopes.

        Every scope the catalog uses (group:verb, read for GET and write otherwise, or a finer verb a route declares) with how many routes it covers; explicit scopes are allowed only by their exact entry. Keys take scopes, group:* or *:read; a key without scopes keeps its role as its only limit.

        ``GET /api/auth/scopes`` · requires any role.
        """
        return self.call("GET", "/api/auth/scopes", query, None)

    def list_inbound_integrations(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List inbound integrations.

        Tokens are never returned; tokenHint is the last four characters. Also the Incident management right.

        ``GET /api/incident-integrations`` · requires administrator.
        """
        return self.call("GET", "/api/incident-integrations", query, None)

    def create_inbound_integration(self, body: Any) -> Any:
        """Create an inbound integration.

        format events_v2, alertmanager, grafana or generic; defaultSeverity 1–4; assetId and escalationPolicyId route triggers no event rule matches. The token and endpoint are returned once.

        ``POST /api/incident-integrations`` · requires administrator.
        Body schema: ``IncidentIntegration`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/incident-integrations", None, body)

    def update_inbound_integration(self, id: str, body: Any) -> Any:
        """Update an inbound integration.

        Current version required.

        ``PUT /api/incident-integrations/{id}`` · requires administrator.
        Body schema: ``IncidentIntegration`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/incident-integrations/{id}", {"id": id}), None, body)

    def delete_inbound_integration(self, id: str) -> Any:
        """Delete an inbound integration.

        ``DELETE /api/incident-integrations/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/incident-integrations/{id}", {"id": id}), None, None)

    def rotate_integration_token(self, id: str) -> Any:
        """Rotate an integration token.

        The old token stops at once; the new one is returned once.

        ``POST /api/incident-integrations/{id}/token`` · requires administrator.
        """
        return self.call("POST", self._path("/api/incident-integrations/{id}/token", {"id": id}), None, None)

    def read_asset_s_incident_settings(self, asset: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an asset's incident settings.

        Escalation policy, default severity and runbooks of an inventory asset.

        ``GET /api/incident-assets/{asset}`` · requires any role.
        """
        return self.call("GET", self._path("/api/incident-assets/{asset}", {"asset": asset}), query, None)

    def save_asset_s_incident_settings(self, asset: str, body: Any) -> Any:
        """Save an asset's incident settings.

        Incident management, administrators, or a manager of the asset's owner group. Current version required.

        ``PUT /api/incident-assets/{asset}`` · requires any role.
        Body schema: ``IncidentAssetSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/incident-assets/{asset}", {"asset": asset}), None, body)

    def list_asset_s_runbooks(self, asset: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List an asset's runbooks.

        ``GET /api/incident-assets/{asset}/runbooks`` · requires any role.
        """
        return self.call("GET", self._path("/api/incident-assets/{asset}/runbooks", {"asset": asset}), query, None)

    def replace_asset_s_runbooks(self, asset: str, body: Any) -> Any:
        """Replace an asset's runbooks.

        kind url (https or this instance), wiki, action, flow, procedure or runbook (refId); alertTypes put a runbook first for incidents from those alert types. At most 30.

        ``PUT /api/incident-assets/{asset}/runbooks`` · requires any role.
        Body schema: ``AssetRunbookList`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/incident-assets/{asset}/runbooks", {"asset": asset}), None, body)

    def read_review(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read a review.

        With the incident's pinned timeline entries; 404 when none exists yet.

        ``GET /api/incidents/{id}/review`` · requires any role.
        """
        return self.call("GET", self._path("/api/incidents/{id}/review", {"id": id}), query, None)

    def save_review(self, id: str, body: Any) -> Any:
        """Save a review.

        sections summary, impact, rootCause, trigger, resolution, wentWell, wentBadly and lucky (Markdown); ownerId; state draft or in_review. Current version required; published reviews are read-only.

        ``PUT /api/incidents/{id}/review`` · requires any role.
        Body schema: ``IncidentReview`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/incidents/{id}/review", {"id": id}), None, body)

    def publish_review(self, id: str) -> Any:
        """Publish a review.

        The commander, the review's owner or Incident management.

        ``POST /api/incidents/{id}/review/publish`` · requires any role.
        """
        return self.call("POST", self._path("/api/incidents/{id}/review/publish", {"id": id}), None, None)

    def reopen_review(self, id: str) -> Any:
        """Reopen a review.

        ``POST /api/incidents/{id}/review/reopen`` · requires any role.
        """
        return self.call("POST", self._path("/api/incidents/{id}/review/reopen", {"id": id}), None, None)

    def list_action_items(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List action items.

        ``GET /api/incidents/{id}/action-items`` · requires any role.
        """
        return self.call("GET", self._path("/api/incidents/{id}/action-items", {"id": id}), query, None)

    def add_action_item(self, id: str, body: Any) -> Any:
        """Add an action item.

        title, ownerId, dueOn (YYYY-MM-DD), priority high, normal or low, externalUrl (https).

        ``POST /api/incidents/{id}/action-items`` · requires any role.
        Body schema: ``ActionItemInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/action-items", {"id": id}), None, body)

    def change_action_item(self, id: str, item: str, body: Any) -> Any:
        """Change an action item.

        Current version required; state open, done or wontfix.

        ``PATCH /api/incidents/{id}/action-items/{item}`` · requires any role.
        Body schema: ``ActionItemInput`` in the OpenAPI contract.
        """
        return self.call("PATCH", self._path("/api/incidents/{id}/action-items/{item}", {"id": id, "item": item}), None, body)

    def delete_action_item(self, id: str, item: str) -> Any:
        """Delete an action item.

        ``DELETE /api/incidents/{id}/action-items/{item}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/incidents/{id}/action-items/{item}", {"id": id, "item": item}), None, None)

    def list_action_items_across_incidents(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List action items across incidents.

        owner (me or a user ID), state open (default), done, wontfix or all; only items of incidents you may read.

        ``GET /api/action-items`` · requires any role.
        """
        return self.call("GET", "/api/action-items", query, None)

    def link_status_page_incident(self, id: str, body: Any) -> Any:
        """Link a status page incident.

        uptimeIncidentId links an existing one; otherwise title, body, state, pageIds (write access needed) and monitorIds create one. The public text is what you send, never the internal title or notes.

        ``POST /api/incidents/{id}/status-page`` · requires any role.
        Body schema: ``StatusPageLink`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/status-page", {"id": id}), None, body)

    def incident_metrics(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Incident metrics.

        from and to (RFC 3339, at most 400 days; default 30 days), groupBy severity, source, team, week or asset. MTTA, MTTR and time to mitigate (mean, median, p90) in seconds, the share acknowledged within 5 minutes, and pages per person with off-hours pages, over incidents you may read. Merged, wholly suppressed and retroactive incidents are left out.

        ``GET /api/incidents/reports`` · requires any role.
        """
        return self.call("GET", "/api/incidents/reports", query, None)

    def list_proposals(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List proposals.

        ``GET /api/incidents/{id}/proposals`` · requires any role.
        """
        return self.call("GET", self._path("/api/incidents/{id}/proposals", {"id": id}), query, None)

    def propose_action(self, id: str, body: Any) -> Any:
        """Propose an action.

        kind run (target {kind action|flow, id}, arguments), transition (target {state mitigated|resolved}), severity (target {severity}) or merge (target {id}); rationale required; expiresMinutes 5–120 (30). Opens an approval (kind incident, sign-in, no self-approval, operators and administrators); approving carries it out as the approver, under their own permissions. At most 10 open per incident.

        ``POST /api/incidents/{id}/proposals`` · requires any role.
        Body schema: ``ProposalInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/incidents/{id}/proposals", {"id": id}), None, body)

    def withdraw_proposal(self, id: str, proposal: str) -> Any:
        """Withdraw a proposal.

        The proposer only; closes its approval.

        ``POST /api/incidents/{id}/proposals/{proposal}/withdraw`` · requires any role.
        """
        return self.call("POST", self._path("/api/incidents/{id}/proposals/{proposal}/withdraw", {"id": id, "proposal": proposal}), None, None)

    def read_incident_s_responder_context(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an incident's responder context.

        One bundle for responders and automated agents: the incident with resources, responders and runbooks; attached alerts with details; who each policy step pages now; the last 100 timeline entries; similar incidents of 90 days with their published review summaries; proposals; and blast radius when the inventory provides it. Filtered like the separate reads; never secrets or contact methods.

        ``GET /api/incidents/{id}/context`` · requires any role.
        """
        return self.call("GET", self._path("/api/incidents/{id}/context", {"id": id}), query, None)

    def list_incident_s_pages(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List an incident's pages.

        Each page's person or Alerter, contact kind, provider, step, state, attempts and last error (addresses scrubbed). Only the paged person sees their own method's hint.

        ``GET /api/incidents/{id}/pages`` · requires any role.
        """
        return self.call("GET", self._path("/api/incidents/{id}/pages", {"id": id}), query, None)

    def retry_page(self, id: str) -> Any:
        """Retry a page.

        A failed or exhausted page, with a fresh set of attempts; 409 when the incident no longer waits for an acknowledgement.

        ``POST /api/incident-pages/{id}/retry`` · requires administrator.
        """
        return self.call("POST", self._path("/api/incident-pages/{id}/retry", {"id": id}), None, None)

    def list_on_call_schedules(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List on-call schedules.

        With who is on call now, the next handoff and gap warnings for 14 days.

        ``GET /api/oncall/schedules`` · requires any role.
        """
        return self.call("GET", "/api/oncall/schedules", query, None)

    def create_on_call_schedule(self, body: Any) -> Any:
        """Create an on-call schedule.

        Incident management, administrators, or a manager of teamId. name, timezone (IANA), layers [{name, rotation daily|weekly|custom, shiftMinutes (custom, 60–525600), handoff, participants (user IDs in order), restrictions [{days 1–7, from HH:MM, to HH:MM}], starts, ends}] (1–10). Daily and weekly shifts follow the wall clock across daylight saving changes.

        ``POST /api/oncall/schedules`` · requires any role.
        Body schema: ``OnCallSchedule`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/oncall/schedules", None, body)

    def read_on_call_schedule(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an on-call schedule.

        Includes overrides and gap warnings for the next 14 days.

        ``GET /api/oncall/schedules/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/oncall/schedules/{id}", {"id": id}), query, None)

    def update_on_call_schedule(self, id: str, body: Any) -> Any:
        """Update an on-call schedule.

        Current version required; layers are replaced.

        ``PUT /api/oncall/schedules/{id}`` · requires any role.
        Body schema: ``OnCallSchedule`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/oncall/schedules/{id}", {"id": id}), None, body)

    def delete_on_call_schedule(self, id: str) -> Any:
        """Delete an on-call schedule.

        409 while an escalation policy uses it.

        ``DELETE /api/oncall/schedules/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/oncall/schedules/{id}", {"id": id}), None, None)

    def list_shifts(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List shifts.

        from and to (RFC 3339, at most 93 days apart; default the next 14 days): each layer's shifts and the final schedule with overrides applied.

        ``GET /api/oncall/schedules/{id}/shifts`` · requires any role.
        """
        return self.call("GET", self._path("/api/oncall/schedules/{id}/shifts", {"id": id}), query, None)

    def list_overrides(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List overrides.

        ``GET /api/oncall/schedules/{id}/overrides`` · requires any role.
        """
        return self.call("GET", self._path("/api/oncall/schedules/{id}/overrides", {"id": id}), query, None)

    def add_override(self, id: str, body: Any) -> Any:
        """Add an override.

        userId (default you), starts, ends (future, at most 93 days), reason. Participants may cover shifts themselves; managers and Incident management for anyone.

        ``POST /api/oncall/schedules/{id}/overrides`` · requires any role.
        Body schema: ``OverrideInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/oncall/schedules/{id}/overrides", {"id": id}), None, body)

    def remove_override(self, id: str, override: str) -> Any:
        """Remove an override.

        Its creator, the people it concerns, managers or Incident management.

        ``DELETE /api/oncall/schedules/{id}/overrides/{override}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/oncall/schedules/{id}/overrides/{override}", {"id": id, "override": override}), None, None)

    def turn_on_i_c_s_feed(self, id: str) -> Any:
        """Turn on the ICS feed.

        Returns the feed URL with its token once; again rotates it.

        ``POST /api/oncall/schedules/{id}/ics`` · requires any role.
        """
        return self.call("POST", self._path("/api/oncall/schedules/{id}/ics", {"id": id}), None, None)

    def turn_off_i_c_s_feed(self, id: str) -> Any:
        """Turn off the ICS feed.

        ``DELETE /api/oncall/schedules/{id}/ics`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/oncall/schedules/{id}/ics", {"id": id}), None, None)

    def who_is_on_call(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Who is on call.

        schedule, policy or asset: each step's people now, and problems (nobody on call, no verified contact method).

        ``GET /api/oncall/now`` · requires any role.
        """
        return self.call("GET", "/api/oncall/now", query, None)

    def your_on_call(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Your on-call.

        Your shifts for 30 days, open incidents you are on, and your open action items.

        ``GET /api/me/oncall`` · requires any role.
        """
        return self.call("GET", "/api/me/oncall", query, None)

    def list_escalation_policies(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List escalation policies.

        ``GET /api/escalation-policies`` · requires any role.
        """
        return self.call("GET", "/api/escalation-policies", query, None)

    def create_escalation_policy(self, body: Any) -> Any:
        """Create an escalation policy.

        Incident management, administrators, or a manager of teamId. steps [{delayMinutes 1–1440, targets [{kind user|schedule|group, id}] (1–10)}] (1–20), repeats 0–9, ackTimeoutMinutes 0–1440, alerterIds (channel posts; administrators choose them), fallback admins or none.

        ``POST /api/escalation-policies`` · requires any role.
        Body schema: ``EscalationPolicy`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/escalation-policies", None, body)

    def read_escalation_policy(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an escalation policy.

        With who each step would page now, and warnings (a step nobody can be paged on).

        ``GET /api/escalation-policies/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/escalation-policies/{id}", {"id": id}), query, None)

    def update_escalation_policy(self, id: str, body: Any) -> Any:
        """Update an escalation policy.

        Current version required. Open incidents continue from their current step.

        ``PUT /api/escalation-policies/{id}`` · requires any role.
        Body schema: ``EscalationPolicy`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/escalation-policies/{id}", {"id": id}), None, body)

    def delete_escalation_policy(self, id: str) -> Any:
        """Delete an escalation policy.

        409 while rules, integrations or assets use it.

        ``DELETE /api/escalation-policies/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/escalation-policies/{id}", {"id": id}), None, None)

    def read_whether_person_can_be_paged(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read whether a person can be paged.

        Kinds, verification and last result only.

        ``GET /api/users/{id}/contact-summary`` · requires administrator.
        """
        return self.call("GET", self._path("/api/users/{id}/contact-summary", {"id": id}), query, None)

    def list_paging_providers(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List paging providers.

        The instance, team and workspace providers you may manage: administrators and Incident management see all, team managers their teams', workspace admins their workspaces'. Secrets are never returned.

        ``GET /api/incident-providers`` · requires any role.
        """
        return self.call("GET", "/api/incident-providers", query, None)

    def add_paging_provider(self, body: Any) -> Any:
        """Add a paging provider.

        scope instance, team or workspace with scopeId; channel email or sms; kind (email for SMTP, an email kind such as sendgrid, or an SMS kind such as twilio) and its destination without recipients. One enabled provider per scope and channel. Addresses pass the SSRF guard for non-administrators.

        ``POST /api/incident-providers`` · requires any role.
        Body schema: ``PagingProviderInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/incident-providers", None, body)

    def update_paging_provider(self, id: str, body: Any) -> Any:
        """Update a paging provider.

        Current version required. Empty secret fields keep the stored values; the scope cannot change.

        ``PUT /api/incident-providers/{id}`` · requires any role.
        Body schema: ``PagingProviderInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/incident-providers/{id}", {"id": id}), None, body)

    def delete_paging_provider(self, id: str) -> Any:
        """Delete a paging provider.

        ``DELETE /api/incident-providers/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/incident-providers/{id}", {"id": id}), None, None)

    def test_paging_provider(self, id: str) -> Any:
        """Test a paging provider.

        Sends one message to your own verified method of its channel; at most 5 an hour.

        ``POST /api/incident-providers/{id}/test`` · requires any role.
        """
        return self.call("POST", self._path("/api/incident-providers/{id}/test", {"id": id}), None, None)

    def list_alerter_destination_kinds(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Alerter destination kinds.

        Every destination: the eight built-in kinds (builtin, with their own fields) and the registered ones with their settings (key, label, type text, url, secret, textarea, select, number or bool, required, options, hint, placeholder, default), group (chat, incident, push, sms, email, automation, other), a link to the provider's setup page, and whether it is a template webhook preset. Installed plugins' providers (plugin API 8) are kinds named plugin:<plugin>:<provider>, with plugin (its name) and format (the message format Notifications renders for it). Registered kinds keep their settings in destination.fields; secret ones are write-only like other secrets.

        ``GET /api/alerters/kinds`` · requires administrator.
        """
        return self.call("GET", "/api/alerters/kinds", query, None)

    def list_alerters(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List Alerters.

        Secret destination fields are never returned; configured lists those that are set.

        ``GET /api/alerters`` · requires administrator.
        """
        return self.call("GET", "/api/alerters", query, None)

    def create_alerter(self, body: Any) -> Any:
        """Create an Alerter.

        kind is slack (also Mattermost), discord, telegram, ntfy, gotify, apprise (destination.url an Apprise API /notify/<key> address, or /notify with destination.targets; optionally destination.tag), email or webhook, or a registered kind from /api/alerters/kinds with its settings in destination.fields. Empty types selects every alert type; minLevel is info, warning or critical; allow and block list environments and stacks by ID, containers as <environment ID>/<name>, uptime monitors (monitor) and monitor tags (monitor-tag) by ID. uptimeDefault ticks the Alerter on new uptime monitors.

        ``POST /api/alerters`` · requires administrator.
        Body schema: ``AlerterInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/alerters", None, body)

    def update_alerter(self, id: str, body: Any) -> Any:
        """Update an Alerter.

        Current version required. Empty secret fields keep their saved values while the kind is unchanged.

        ``PUT /api/alerters/{id}`` · requires administrator.
        Body schema: ``AlerterInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/alerters/{id}", {"id": id}), None, body)

    def delete_alerter(self, id: str) -> Any:
        """Delete an Alerter.

        Also removes its delivery history.

        ``DELETE /api/alerters/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/alerters/{id}", {"id": id}), None, None)

    def send_test_notification(self, id: str) -> Any:
        """Send a test notification.

        Sends immediately; 502 reports the destination's error.

        ``POST /api/alerters/{id}/test`` · requires administrator.
        """
        return self.call("POST", self._path("/api/alerters/{id}/test", {"id": id}), None, None)

    def read_activity_history(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read activity history.

        Newest first, 200 per page (limit 1–500). before=<id> continues after the last entry shown. Filters: actor (exact), action (exact, or a prefix ending in . or *), resource (substring), outcome (exact, or failure for anything but success), category (change, identity, execution, request, access, authentication, authorization), q (text in any field or the details), from and to (RFC 3339 or YYYY-MM-DD).

        ``GET /api/audit`` · requires administrator.
        """
        return self.call("GET", "/api/audit", query, None)

    def list_audit_filter_values(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List audit filter values.

        Actors and actions that appear in the trail, and the categories.

        ``GET /api/audit/facets`` · requires administrator.
        """
        return self.call("GET", "/api/audit/facets", query, None)

    def export_activity_history(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Export activity history.

        The entries matching the same filters as GET /api/audit, oldest first, up to 100000 (limit), as format=jsonl (default) or csv, with sequence numbers and digests. Audited.

        ``GET /api/audit/export`` · requires administrator.
        """
        return self.call("GET", "/api/audit/export", query, None)

    def verify_audit_chain(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Verify the audit chain.

        Seals finished entries, then recomputes every digest from the anchor: removed entries show as missing sequence numbers, changed ones as digests that do not match. Audited.

        ``GET /api/audit/verify`` · requires administrator.
        """
        return self.call("GET", "/api/audit/verify", query, None)

    def read_audit_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read audit settings.

        ``GET /api/audit/settings`` · requires administrator.
        """
        return self.call("GET", "/api/audit/settings", query, None)

    def save_audit_settings(self, body: Any) -> Any:
        """Save audit settings.

        retentionDays 30–3650, or 0 to keep everything; entries are pruned only after every enabled destination forwarded them, and the chain continues from the last pruned digest. recordReads records reads of logs, inspections, sources, file contents, exports and terminals. Current version required.

        ``PUT /api/audit/settings`` · requires administrator.
        Body schema: ``AuditSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/audit/settings", None, body)

    def list_audit_destinations(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List audit destinations.

        Syslog servers and HTTP collectors that receive the trail, with their position, lag and last error. Header values are never returned.

        ``GET /api/audit/destinations`` · requires administrator.
        """
        return self.call("GET", "/api/audit/destinations", query, None)

    def create_audit_destination(self, body: Any) -> Any:
        """Create an audit destination.

        kind syslog (address host:port, transport udp, tcp or tls with RFC 6587 octet counting, format rfc5424, cef or json) or http (an http(s) URL, format json lines or splunk HEC, optional header such as Authorization, write-only). categories limits what is sent; sources are audit and service (Core and worker logs). New destinations start at the newest entry unless backfill is set. Delivery is at least once: the position moves only after the destination accepts a batch.

        ``POST /api/audit/destinations`` · requires administrator.
        Body schema: ``AuditDestinationInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/audit/destinations", None, body)

    def update_audit_destination(self, id: str, body: Any) -> Any:
        """Update an audit destination.

        Current version required. An empty headerValue keeps the saved one unless clearHeader is set.

        ``PUT /api/audit/destinations/{id}`` · requires administrator.
        Body schema: ``AuditDestinationInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/audit/destinations/{id}", {"id": id}), None, body)

    def delete_audit_destination(self, id: str) -> Any:
        """Delete an audit destination.

        ``DELETE /api/audit/destinations/{id}`` · requires administrator.
        """
        return self.call("DELETE", self._path("/api/audit/destinations/{id}", {"id": id}), None, None)

    def send_test_entry(self, id: str) -> Any:
        """Send a test entry.

        502 with the destination's error when it does not accept it.

        ``POST /api/audit/destinations/{id}/test`` · requires administrator.
        """
        return self.call("POST", self._path("/api/audit/destinations/{id}/test", {"id": id}), None, None)

    def list_resources(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List resources.

        The catalog of environments, stacks, repositories, resource syncs, GitOps automations, procedures, Actions, schedules, registries and Git webhooks with their tags, descriptions and quick links. Viewers and operators see environments only. Filter with kind, tag and q (name, context, description, tags, links); sort name, kind or context; order asc or desc; limit 1–500 (default 50); offset. kinds counts matches per kind; tags lists every tag in use.

        ``GET /api/resources`` · requires any role.
        """
        return self.call("GET", "/api/resources", query, None)

    def update_resource_details(self, kind: str, id: str, body: Any) -> Any:
        """Update resource details.

        Replaces the description (500 characters), tags (20 of 40 characters) and quick links (10 http or https addresses). Environment tags are the same tags servers and onboarding keys use.

        ``PUT /api/resources/{kind}/{id}`` · requires administrator.
        Body schema: ``ResourceDetails`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/resources/{kind}/{id}", {"kind": kind, "id": id}), None, body)

    def list_inventory_assets(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List inventory assets.

        Assets the caller may read (resource mode, Automation workspaces, website membership and plugin asset rules apply); merged facets are shown once. Filters: kind (repeatable), q (name, key, identifiers, tags, description), tag, project, owner, criticality, effectiveCriticality, stage, lifecycle, health, source, warrantyBefore, state (present by default; missing, removed or any), automation=hide. groupBy returns counts per kind, project, owner, stage, server, workspace, site or tag:<key>. sort name, kind, criticality, health or location; order desc. offset; limit up to 500. attention counts what needs a look among readable assets.

        ``GET /api/inventory/assets`` · requires any role.
        """
        return self.call("GET", "/api/inventory/assets", query, None)

    def create_manual_asset(self, body: Any) -> Any:
        """Create a manual asset.

        kind service, hardware or external; name 1–120 characters; attributes as in PUT …/attributes. Needs the Inventory management right, or for a service, being a manager of its owner group. Audited.

        ``POST /api/inventory/assets`` · requires any role.
        Body schema: ``InventoryManualInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/inventory/assets", None, body)

    def read_inventory_asset(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an inventory asset.

        By ID or key. 404 when the caller may not read it. Facets the caller may not read are left out (a merged server shows its Proxmox facet only with Infrastructure administration). Facts never contain secrets.

        ``GET /api/inventory/assets/{id}`` · requires any role.
        """
        return self.call("GET", self._path("/api/inventory/assets/{id}", {"id": id}), query, None)

    def remove_manual_asset(self, id: str) -> Any:
        """Remove a manual asset.

        Manual assets only (409 for discovered ones); needs the Inventory management right. Its edges go with it; history stays for the audit trail's retention. Audited.

        ``DELETE /api/inventory/assets/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/inventory/assets/{id}", {"id": id}), None, None)

    def update_asset_s_attributes(self, id: str, body: Any) -> Any:
        """Update an asset's attributes.

        Owner, project, criticality, stage, lifecycle, hardware and warranty fields, notes, tags, description and quick links. Needs write on the asset's resource, the right for its area (Infrastructure administration, Backup operations), the Inventory management right, or for criticality and stage being a manager of its owner group. version is required; 409 when it changed. A hardware field that differs from what discovery reports is kept as an override. Audited as inventory.attributes with the diff.

        ``PUT /api/inventory/assets/{id}/attributes`` · requires any role.
        Body schema: ``InventoryAttributes`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/inventory/assets/{id}/attributes", {"id": id}), None, body)

    def list_asset_s_relationships(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List an asset's relationships.

        direction in, out or both (default); depth 1–4 (default 1); types filters edge types (comma-separated); state active (default), suggested or stale. Edges to assets the caller may not read are left out.

        ``GET /api/inventory/assets/{id}/relationships`` · requires any role.
        """
        return self.call("GET", self._path("/api/inventory/assets/{id}/relationships", {"id": id}), query, None)

    def read_asset_s_change_history(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an asset's change history.

        Newest first, 200 at a time; before (a change ID) pages. Diffs cover tracked facts, attributes and edges.

        ``GET /api/inventory/assets/{id}/history`` · requires any role.
        """
        return self.call("GET", self._path("/api/inventory/assets/{id}/history", {"id": id}), query, None)

    def read_asset_s_timeline(self, id: str, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read an asset's timeline.

        History merged with the asset's alerts and open incidents, newest first. from and to (RFC 3339) bound it; the last 30 days by default.

        ``GET /api/inventory/assets/{id}/timeline`` · requires any role.
        """
        return self.call("GET", self._path("/api/inventory/assets/{id}/timeline", {"id": id}), query, None)

    def add_note_to_asset(self, id: str, body: Any) -> Any:
        """Add a note to an asset.

        kind note or maintenance; text up to 4,000 characters. Needs the same access as attributes. Audited.

        ``POST /api/inventory/assets/{id}/notes`` · requires any role.
        Body schema: ``InventoryNoteInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/inventory/assets/{id}/notes", {"id": id}), None, body)

    def split_merged_asset(self, id: str, body: Any) -> Any:
        """Split a merged asset.

        Separates the named facets; the pairs are never merged again automatically. Needs the Inventory management or Infrastructure administration right. Audited.

        ``POST /api/inventory/assets/{id}/split`` · requires any role.
        Body schema: ``InventorySplitInput`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/inventory/assets/{id}/split", {"id": id}), None, body)

    def change_several_assets(self, body: Any) -> Any:
        """Change several assets.

        Up to 500 asset IDs; sets owner group, project, criticality or stage, and adds or removes tags, on each asset the caller may change. refused says why the others were left. Audited.

        ``PUT /api/inventory/bulk`` · requires any role.
        Body schema: ``InventoryBulkInput`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/inventory/bulk", None, body)

    def find_asset_by_key_or_identifier(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Find an asset by key or identifier.

        key (also environment:<id> and Compliance's stack:<environment>/<project>), or identifier as scheme:value (serial, mac, smbios-uuid, machine-id, cloud-instance:<provider>:<id>, fqdn, ip, s3-bucket …). 404 when none the caller may read matches.

        ``GET /api/inventory/lookup`` · requires any role.
        """
        return self.call("GET", "/api/inventory/lookup", query, None)

    def add_relationship(self, body: Any) -> Any:
        """Add a relationship.

        from and to are asset IDs or keys; type runs-on, part-of, depends-on, routes-to, backed-up-by, monitored-by, stores-on or provisions; via optional; reason required. Needs write (or the Inventory management right) on from and read on to. 409 for a runs-on or part-of cycle or a duplicate. Audited.

        ``POST /api/inventory/edges`` · requires any role.
        Body schema: ``InventoryEdgeInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/inventory/edges", None, body)

    def remove_relationship(self, id: str) -> Any:
        """Remove a relationship.

        Manual and imported relationships only; discovered and plugin ones go with their evidence. Same access as adding. Audited.

        ``DELETE /api/inventory/edges/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/inventory/edges/{id}", {"id": id}), None, None)

    def confirm_or_reject_suggested_relationship(self, id: str, body: Any) -> Any:
        """Confirm or reject a suggested relationship.

        decision confirm (it becomes manual, keeping its evidence) or reject (never suggested again); for a stale relationship, confirm keeps it and reject removes it. Same access as adding. Audited.

        ``POST /api/inventory/edges/{id}/decision`` · requires any role.
        Body schema: ``InventoryDecision`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/inventory/edges/{id}/decision", {"id": id}), None, body)

    def list_identity_matches(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List identity matches.

        Pairs of assets that may be the same machine (weak identifiers), and conflicting claims of strong ones (conflict). state suggested (default), accepted, rejected or all. Needs the Inventory management or Infrastructure administration right.

        ``GET /api/inventory/matches`` · requires any role.
        """
        return self.call("GET", "/api/inventory/matches", query, None)

    def accept_or_reject_identity_match(self, id: str, body: Any) -> Any:
        """Accept or reject an identity match.

        decision accept (merges, the primary facet chosen by precedence) or reject. Same right as listing. Audited as inventory.merge.accept or inventory.merge.reject.

        ``POST /api/inventory/matches/{id}/decision`` · requires any role.
        Body schema: ``InventoryDecision`` in the OpenAPI contract.
        """
        return self.call("POST", self._path("/api/inventory/matches/{id}/decision", {"id": id}), None, body)

    def read_service_map(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the service map.

        focus (an asset ID or key) with depth 1–4 (default 2) and direction, or the whole readable inventory. The list's filters, types (edge types) and automation=show (Automation and delivery kinds are hidden by default). Over 400 assets without a focus (or grouped=1) returns groups by groupBy (kind by default) with counts, health and edges between groups; expand names groups to open. layers adds incidents, findings or changes (last 24 hours); suggested=1 adds suggested edges. At most 1,500 assets (truncated).

        ``GET /api/inventory/graph`` · requires any role.
        """
        return self.call("GET", "/api/inventory/graph", query, None)

    def read_asset_health(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read asset health.

        ids (up to 500, comma-separated or repeated). State down, degraded, maintenance, ok or unknown with its reasons, and the atRisk, unprotected and unwatched markers. Assets the caller may not read are left out.

        ``GET /api/inventory/health`` · requires any role.
        """
        return self.call("GET", "/api/inventory/health", query, None)

    def analyse_impact_of_operation(self, body: Any) -> Any:
        """Analyse the impact of an operation.

        targets (asset IDs or keys) with operation (stop, restart, reboot, upgrade, delete, restore, scale-down, disconnect, down), or route (a catalog method and actual path) resolved through the operation registry (404 when the route has no impact analysis). Down, interrupted, reduced capacity, at risk, unprotected and will-alert groups; owners and on-call; incidents, maintenance and recent changes. hidden counts affected assets the caller may not read, without naming them. incomplete when the depth or size cap was reached. policy says what the impact policy asks of the confirmation. Reads only; nothing is recorded.

        ``POST /api/inventory/impact`` · requires any role.
        Body schema: ``InventoryImpactInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/inventory/impact", None, body)

    def export_inventory(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Export the inventory.

        format csv (default) or json; what assets (default) or graph (json: nodes and edges). The list's filters. Only assets the caller may read; facts as collected; never secrets. Up to 100,000 rows. Audited as inventory.export with the filters and the row count.

        ``GET /api/inventory/export`` · requires any role.
        """
        return self.call("GET", "/api/inventory/export", query, None)

    def import_manual_assets_from_c_s_v(self, body: Any) -> Any:
        """Import manual assets from CSV.

        csv (2 MiB, 5,000 rows) with a header row naming name and attribute fields (kind, manufacturer, model, serial, assetTag, supplier, orderRef, purchaseDate, cost, currency, warrantyEnd, supportEnd, endOfLife, site, location, rack, rackUnit, lifecycle, stage, criticality, notes, tags (;-separated), description). Rows update the manual asset with the same asset tag or serial, else create one. dryRun reports what would happen. Needs the Inventory management right. Audited.

        ``POST /api/inventory/import`` · requires any role.
        Body schema: ``InventoryImportInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/inventory/import", None, body)

    def list_asset_kinds(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List asset kinds.

        Core's and installed plugins' asset kinds with their category, icon, fact fields and whether the map hides them by default, and the edge types.

        ``GET /api/inventory/kinds`` · requires any role.
        """
        return self.call("GET", "/api/inventory/kinds", query, None)

    def list_inventory_sources(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List inventory sources.

        Each collector's last run, duration, asset and edge counts, error and unreachable scopes (environments, clusters, repositories).

        ``GET /api/inventory/sources`` · requires administrator.
        """
        return self.call("GET", "/api/inventory/sources", query, None)

    def collect_inventory_source_now(self, source: str) -> Any:
        """Collect an inventory source now.

        Runs the collector (up to 2 minutes), then correlation. 502 with why when it fails. Audited.

        ``POST /api/inventory/sources/{source}/collect`` · requires administrator.
        """
        return self.call("POST", self._path("/api/inventory/sources/{source}/collect", {"source": source}), None, None)

    def list_saved_inventory_views(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List saved inventory views.

        The caller's own views and those shared with their groups or the organization. Data in a view is always read as the viewer.

        ``GET /api/inventory/views`` · requires any role.
        """
        return self.call("GET", "/api/inventory/views", query, None)

    def save_inventory_view(self, body: Any) -> Any:
        """Save an inventory view.

        kind map or list; ownerKind user (default), group (its managers) or organization (administrators); query and positions are JSON objects (256 KiB together). Up to 100 views per person. Sharing is audited.

        ``POST /api/inventory/views`` · requires any role.
        Body schema: ``InventoryViewInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/inventory/views", None, body)

    def update_saved_inventory_view(self, id: str, body: Any) -> Any:
        """Update a saved inventory view.

        Its owner, a manager of its group, or an administrator; version required, 409 when it changed.

        ``PUT /api/inventory/views/{id}`` · requires any role.
        Body schema: ``InventoryViewInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/inventory/views/{id}", {"id": id}), None, body)

    def delete_saved_inventory_view(self, id: str) -> Any:
        """Delete a saved inventory view.

        Its owner, a manager of its group, or an administrator.

        ``DELETE /api/inventory/views/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/inventory/views/{id}", {"id": id}), None, None)

    def list_projects(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List projects.

        Every project with the number of readable assets in it (their effective project). Projects group and scope assets; they grant no access.

        ``GET /api/inventory/projects`` · requires any role.
        """
        return self.call("GET", "/api/inventory/projects", query, None)

    def create_project(self, body: Any) -> Any:
        """Create a project.

        Needs the Inventory management right. name 1–80 characters, unique ignoring case. Audited.

        ``POST /api/inventory/projects`` · requires any role.
        Body schema: ``InventoryProjectInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/inventory/projects", None, body)

    def update_project(self, id: str, body: Any) -> Any:
        """Update a project.

        Needs the Inventory management right. Audited.

        ``PUT /api/inventory/projects/{id}`` · requires any role.
        Body schema: ``InventoryProjectInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/inventory/projects/{id}", {"id": id}), None, body)

    def delete_project(self, id: str) -> Any:
        """Delete a project.

        Needs the Inventory management right. Assets keep everything else; their project is cleared. Audited.

        ``DELETE /api/inventory/projects/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/inventory/projects/{id}", {"id": id}), None, None)

    def read_backstage_import_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the Backstage import settings.

        Repositories whose catalog-info.yaml files are imported, their paths and the last import's entity count and errors.

        ``GET /api/inventory/backstage`` · requires administrator.
        """
        return self.call("GET", "/api/inventory/backstage", query, None)

    def update_backstage_import_settings(self, body: Any) -> Any:
        """Update the Backstage import settings.

        repositories: [{repositoryId, paths}] (up to 100 repositories and 50 YAML paths each, inside the repository). A read-only import: Component and System become services, Resource an external asset (or the asset its wemanageit.io/asset annotation names), Domain a project, dependsOn and partOf edges; nothing is written to the repositories and no location URL is followed. Audited.

        ``PUT /api/inventory/backstage`` · requires administrator.
        Body schema: ``InventoryBackstage`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/inventory/backstage", None, body)

    def read_inventory_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read inventory settings.

        Collection interval, inference (network inference separately), DNS enrichment (on by default), warranty alert days, owner requirement and the impact policy. History retention follows the audit trail's.

        ``GET /api/inventory/settings`` · requires administrator.
        """
        return self.call("GET", "/api/inventory/settings", query, None)

    def update_inventory_settings(self, body: Any) -> Any:
        """Update inventory settings.

        collectSeconds 60–3600; warrantyAlertDays up to four of 1–730; requireOwnerFor and impactPolicy.typedConfirmation 0–4. DNS enrichment resolves domains through the probe guard's resolver and never connects. Audited.

        ``PUT /api/inventory/settings`` · requires administrator.
        Body schema: ``InventorySettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/inventory/settings", None, body)

    def search_everything(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Search everything.

        q of 1–200 characters in the search query language (docs/SEARCH.md); kinds limits it to types (comma-separated). Up to 8 matches per type from the caller's scope, ranked, with matching commands; a one-character query searches the caller's recent items. Results never include what the caller cannot open, and more is computed in their scope. While the index is first built, answers come from the previous search. detail picks how much each hit carries: minimal (name, type, ID and where it opens), basic (adds context: server, stack, workspace, folder), standard (adds status), detailed (adds snippet, the text other than the name that matched with UTF-16 match offsets, and tags), full (adds fields, the type’s key fields, detail and changed) or custom; fields adds items (location, status, snippet, tags, keys, description, changed). Without either, hits carry context and detail as before. Every item comes from what the caller may open.

        ``GET /api/search`` · requires any role.
        """
        return self.call("GET", "/api/search", query, None)

    def search_resources(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Search resources.

        q, kinds, cursor, limit (1–100, default 25) and facets=1 for facet counts. Totals and facets count only what is in the caller's scope; a reference facet (server, workspace) names only what the caller can see. detail and fields as for GET /api/search.

        ``GET /api/search/results`` · requires any role.
        """
        return self.call("GET", "/api/search/results", query, None)

    def search_logs_executions_audit_and_alert_history(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Search logs, executions, audit and alert history.

        q with in: (logs, executions, scripts, audit, alerts, incidents; several are merged by time), from and to (RFC 3339, a date or relative such as -24h; the last 24 hours by default), cursor, limit (1–500, default 100), histogram=1. Newest first. Time-boxed to 3 seconds: partial is set when time ran out, and nextCursor continues. A source the caller may not search is reported as unknown. Executions and scripts are matched by whole words.

        ``GET /api/search/text`` · requires any role.
        """
        return self.call("GET", "/api/search/text", query, None)

    def list_searchable_types_and_fields(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List searchable types and fields.

        Types, their fields and sidebar section, and the text sources (in:) the caller may search. Types whose section the caller hid are left out, and so are their results in every search.

        ``GET /api/search/types`` · requires any role.
        """
        return self.call("GET", "/api/search/types", query, None)

    def suggest_field_values(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Suggest field values.

        field and prefix; up to 20 values from the caller's scope.

        ``GET /api/search/suggest`` · requires any role.
        """
        return self.call("GET", "/api/search/suggest", query, None)

    def list_commands(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List commands.

        Commands the caller may run, for the command palette; type and id add the commands on that result. Running one calls its own endpoint, with its own checks, step-up and approvals.

        ``GET /api/search/commands`` · requires any role.
        """
        return self.call("GET", "/api/search/commands", query, None)

    def list_saved_searches(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """List saved searches.

        The caller's saved searches and those shared with their groups and workspaces. Results are always computed as the person viewing them.

        ``GET /api/search/saved`` · requires any role.
        """
        return self.call("GET", "/api/search/saved", query, None)

    def save_search(self, body: Any) -> Any:
        """Save a search.

        name, query, scope (all, entities, records or logs), pinned, sharedWith (group:<id> or workspace:<id> the caller belongs to; not individuals, not Everyone).

        ``POST /api/search/saved`` · requires any role.
        Body schema: ``SavedSearchInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/search/saved", None, body)

    def update_saved_search(self, id: str, body: Any) -> Any:
        """Update a saved search.

        Owner only. version must match (409 otherwise).

        ``PUT /api/search/saved/{id}`` · requires any role.
        Body schema: ``SavedSearchInput`` in the OpenAPI contract.
        """
        return self.call("PUT", self._path("/api/search/saved/{id}", {"id": id}), None, body)

    def delete_saved_search(self, id: str) -> Any:
        """Delete a saved search.

        Owner only.

        ``DELETE /api/search/saved/{id}`` · requires any role.
        """
        return self.call("DELETE", self._path("/api/search/saved/{id}", {"id": id}), None, None)

    def record_opened_result(self, body: Any) -> Any:
        """Record an opened result.

        type and id of a result the caller opened; ranks the caller's own results. Results the caller cannot see are ignored.

        ``POST /api/search/recent`` · requires any role.
        Body schema: ``SearchRecentInput`` in the OpenAPI contract.
        """
        return self.call("POST", "/api/search/recent", None, body)

    def search_index_status(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Search index status.

        Generation, rebuild progress, documents per type, queued changes and their lag, the indexes search builds on other tables, and whether pg_trgm is available (with a warning when it is not).

        ``GET /api/search/status`` · requires administrator.
        """
        return self.call("GET", "/api/search/status", query, None)

    def rebuild_search_index(self) -> Any:
        """Rebuild the search index.

        Rebuilds every type on the active Core; search keeps answering from the current index. At most once an hour.

        ``POST /api/search/rebuild`` · requires administrator.
        Returns the queued execution; see ``Client.wait_for_job``.
        """
        return self.call("POST", "/api/search/rebuild", None, None)

    def read_search_settings(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read search settings.

        auditQueryText: whether search queries are recorded in the audit trail (redacted).

        ``GET /api/search/settings`` · requires administrator.
        """
        return self.call("GET", "/api/search/settings", query, None)

    def save_search_settings(self, body: Any) -> Any:
        """Save search settings.

        ``PUT /api/search/settings`` · requires administrator.
        Body schema: ``SearchSettings`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/search/settings", None, body)

    def read_your_search_detail(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read your search detail.

        How much you see of each search result: level (minimal, the default, basic, standard, detailed, full or custom) and items, what custom shows (name, type, location, status, snippet, tags, description, id, changed and key:<type>/<field>). Follows your account to every browser.

        ``GET /api/me/search`` · requires any role.
        """
        return self.call("GET", "/api/me/search", query, None)

    def save_your_search_detail(self, body: Any) -> Any:
        """Save your search detail.

        level and items as returned; name is always shown. At most 300 items.

        ``PUT /api/me/search`` · requires any role.
        Body schema: ``SearchPrefs`` in the OpenAPI contract.
        """
        return self.call("PUT", "/api/me/search", None, body)

    def read_dashboard_summary(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read the dashboard summary.

        Environment, server and open alert counts for everyone. Administrators also get backups (enabled policies, those needing attention, those failing), executions (running, queued; failed and succeeded in the last 24 hours), GitOps automations failing or waiting, enabled schedules with failed or blocked runs in the last 24 hours, and servers whose certificates expire within 14 days. Alerts and counts about a section the caller hid are left out, except critical alerts.

        ``GET /api/summary`` · requires any role.
        """
        return self.call("GET", "/api/summary", query, None)

    def read_what_needs_attention(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Read what needs attention.

        The dashboard's attention queue: open warning and critical alerts, approvals the caller may answer, and the caller's actionable vulnerabilities (P1 and P2, known exploited, overdue); administrators also get failed executions in the last 24 hours and server certificates expiring within 14 days. Critical items first, then newest. Each item names the page and resource where it is handled. unavailable lists sources that could not be read. Items about a section the caller hid (or an administrator hid for them) are left out, except critical ones.

        ``GET /api/attention`` · requires any role.
        """
        return self.call("GET", "/api/attention", query, None)

    def download_open_a_p_i_specification(self, query: Optional[Mapping[str, Any]] = None) -> Any:
        """Download the OpenAPI specification.

        OpenAPI 3.1.0 contract for this checkout's management HTTP API. Agent transport and signed provider webhooks are separate protocols documented in AGENT-SETUP.md, GIT.md and PROCEDURES.md.

        ``GET /api/openapi.json`` · requires any role.
        """
        return self.call("GET", "/api/openapi.json", query, None)
