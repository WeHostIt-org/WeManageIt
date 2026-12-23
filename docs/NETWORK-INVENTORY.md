# Network Inventory

**Infrastructure > Network Inventory** is the plan of your network: which addresses you have, what uses them, and where the devices are. Agents can report what they see, so the page also shows where the plan and the network differ.

Everyone signed in who may read the inventory reads it. Adding and changing needs the **Inventory management** right, or write permission on a prefix or a site ([Who Can Do What](#who-can-do-what)).

## Prefixes and Addresses

**Prefixes** lists your networks as a tree, IPv4 and IPv6. A network is shown inside the smallest one around it, with how full it is and the next free address.

- **Status:** Active hands out addresses. A Container only holds smaller networks. Reserved and Deprecated hand out nothing.
- **Role** is free text, such as Production or Management.
- **Hand Out Every Address** also uses the first and last address, as a NAT pool does. Networks of /31 and /127 always do.
- **Addresses** in a row opens what is written down in that network.
- **Ranges** keep addresses from being handed out, such as those of a DHCP server.

Every object can have a description, tags and custom fields. Search looks in all of them.

### Routing domains

The same addresses can be used twice when they are in different **Routing Domains** (VRFs). You need none if every network of yours has its own addresses.

### Reserving

**Reserve** takes the next free addresses, up to 64 at a time, or the next free network of a length. A reservation stays until it is released, or ends by itself after the time you choose.

Pipelines and templates do the same through the API:

```bash
curl -X POST https://manage.example.com/api/ipam/reservations \
  -H "Authorization: Bearer $WMI_API_KEY" -H "Content-Type: application/json" \
  -d '{"prefix":"192.0.2.0/24","key":"web-server-7","dnsName":"web7.example.com"}'
```

`key` names the reservation. Sending the same request again gives the same address, so a pipeline that runs twice takes one address. Two requests at the same moment never get the same one. `DELETE /api/ipam/reservations?key=web-server-7` releases it.

## VLANs, Sites, Racks and Devices

- **VLANs** have a number, a name, a site and a group. Numbers are unique within a **VLAN Group**. The **VLAN Map** shows which numbers of each group are used, for which prefixes, and which are free.
- **Sites** can be inside each other, such as a room in a building.
- **Racks** are in a site. **Elevation** draws a rack from the front and the rear, with the power feeds it has.
- **Devices** are switches, routers, servers and anything else with a place in a rack or an address. A device takes one or more units on one side or both; two devices cannot take the same ones. **Inventory Asset** links it to its entry in the [Inventory](INVENTORY.md).
- **Interfaces** belong to a device and have a MAC address, a type, a speed and a VLAN.
- **Cables** join two interfaces. An interface has one cable.
- **Map** draws devices with their cables. Dashed lines join devices whose agents saw each other in the last 7 days. The same links are in a table below it.

## Deleting

Before anything is deleted, WeManageIt lists what names it: the interfaces of a device, the addresses in a prefix, servers that connect from it, and firewall rules that contain it. You type its name to go on. A routing domain that still holds networks or addresses cannot be deleted.

Deleting a prefix leaves the addresses in it. Deleting a device deletes its interfaces and their cables.

## Discovery

Discovery is off until an administrator turns it on under **Settings**.

- **Ask Agents:** agents report their interfaces, addresses, routes and neighbours. They only read them. Every server becomes a device with its interfaces and addresses. Interfaces of containers are left out.
- **Add Cloud Servers:** the addresses of [cloud servers](CLOUD.md) are written down.
- **DHCP servers:** a [plugin](PLUGINS.md#dhcp-leases-and-dns-records-api-18) can read the leases of a DHCP server. Each one is turned on by itself under **Discovery > Sources**.

An agent from before this feature says that it needs an update. Discovery never changes what a person wrote down: it fills in what is empty and says what differs.

What an agent reports is not taken on trust. It adds addresses nobody wrote down, and fills in the MAC address, interface and last sighting of an address that exists only when the address is on that server's own interfaces already, or in a network you put the server in: the prefix and the device have the same **Site**, or somebody wrote down another address of the server in that prefix. What it reports about any other address counts for the findings below and changes no record.

One look runs at a time. **Look Now** within a minute of the last look asks nothing again and only compares with the plan.

### Findings

| Finding | Meaning |
| --- | --- |
| Used Twice | Two devices use one address at the same time. An address with the role Shared may |
| Network Differs | A server uses another network length than the plan |
| Unknown Network | A server is in a network the plan does not have |
| Unknown Address | An address answers that nobody wrote down |
| No Longer Seen | Nothing has reported an address for the days you set (30) |
| Never Seen | An address is assigned, and nothing has ever reported it |

**Write Down** adds an unknown address or network to the plan. **Ignore** asks for a reason and keeps it with your name. A finding goes away by itself when the difference does.

## DNS

With a [plugin](PLUGINS.md#dhcp-leases-and-dns-records-api-18) that keeps DNS records, an administrator adds the zones to follow. WeManageIt then compares the DNS names of your addresses with the provider's A, AAAA and PTR records.

Choose the records that are missing or different, then **Change**. Another administrator approves the change first, unless that is turned off under **Settings**; turning it off needs a recent sign-in. If a record changed at the provider in the meantime, it is left alone and the change says so.

Records that are not in the plan are only listed. WeManageIt never deletes a DNS record.

## Import and Export

**Export** gives everything as JSON, or one kind as CSV. CSV cells that a spreadsheet would run as a formula start with an apostrophe; an import takes it off again.

**Import** takes:

- an export from here,
- CSV with the columns the page names,
- the lists of NetBox, as its API answers them or as its CSV exports,
- the lists of phpIPAM, the same way.

For several kinds at once, use a JSON file with one list per kind, such as `{"sites": […], "prefixes": […]}`.

**Preview Import** shows what would be added and changed, and what the file has that WeManageIt does not keep. An import takes in the whole file or nothing. A file has at most 20,000 lines and 12 MiB.

## Who Can Do What

| | Read | Reserve | Change | Discovery and DNS |
| --- | --- | --- | --- | --- |
| Administrator | Yes | Yes | Yes | Yes |
| **Inventory management** right | Yes | Yes | Yes | Read, look now, ignore findings |
| Permission on a prefix or site | From read | From execute | From write | No |
| Everyone else signed in | Yes, unless resource mode is on | No | No | No |

A permission on a prefix covers the networks, ranges and addresses in it. A permission on a site covers the sites in it, their racks, devices, interfaces, VLANs and power feeds, and the prefixes of the site. What someone may not read shows as **Hidden** where another object names it. See [Permissions](PERMISSIONS.md).

Settings, sources, zones and DNS changes need an administrator. Every change is in the audit log with the object before and after.

## In a Tenant

A tenant has a **Network** tab with its own plan: prefixes, addresses, VLANs, sites, racks, devices, cables, the map, reservations, import and export. Tenant Operators, Admins and Owners change it, everyone else in the tenant reads it. The database keeps tenants apart, so two tenants can use the same addresses.

Discovery, findings, sources, settings and DNS are closed in tenants. They read the platform's servers, cloud accounts and plugins. See [Tenancy](TENANCY.md#open-and-closed-modules).

## API, Command Line and AI Tools

- API: `/api/ipam/…`, described in the [API](API.md). `GET /api/ipam/kinds` lists every kind of object and its fields.
- [Command line](CLI.md#network-inventory): `wmi network search`, `prefixes`, `reserve`, `release`, `import` and `export`.
- [MCP](MCP.md): `wmi_network_search` and `wmi_network_prefixes`, read-only.

The page is part of the full WeManageIt, not of the standalone editions.
