# The agent's rpm, built from ready files by scripts/package-agent.sh:
# nothing is compiled here.
%global debug_package %{nil}
%global __os_install_post %{nil}
%global _build_id_links none

Name: wemanageit-agent
Version: %{agent_version}
Release: 1
Summary: WeManageIt outbound server agent
License: AGPL-3.0-only
Requires: systemd
Recommends: openssl
AutoReqProv: no

%description
Connects this server to a WeManageIt Core over outbound HTTPS. After
installing it, run wemanageit-agent-setup.

%install
cp -a %{agent_tree}/. %{buildroot}/

%files
%defattr(-,root,root,-)
/usr/lib/wemanageit-agent
/usr/lib/systemd/system/wemanageit-agent.service
/usr/sbin/wemanageit-agent-setup
/usr/share/doc/wemanageit-agent

%post
/usr/lib/wemanageit-agent/agent-files.sh install

%preun
# Zero packages are left after a removal; an upgrade leaves one. The files
# are gone by the time postun would run, so all of it happens here.
if [ "$1" -eq 0 ]; then
	/usr/lib/wemanageit-agent/agent-files.sh stop
	/usr/lib/wemanageit-agent/agent-files.sh remove
fi
