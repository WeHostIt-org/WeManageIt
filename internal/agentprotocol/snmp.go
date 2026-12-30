package agentprotocol

// SNMPReadTask reads a device on a server's network over SNMP once, for
// Read Now in the SNMP device's form (docs/OBSERVABILITY.md, "SNMP
// Devices"). Its body is a snmp.Device and its answer a snmp.Reading. The
// agent needs -uptime, like the SNMP checks of Status monitors.
const SNMPReadTask = "snmp-read"

// SNMPJob is the prefix of a ScrapeResult's job that is an SNMP device's
// reading; the device's ID follows it. Scrape job names have no colon.
const SNMPJob = "snmp:"
