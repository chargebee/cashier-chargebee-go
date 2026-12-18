package cashier

// Version is the package's version. Chargebee gets it in the User-Agent header
// of every request, as "Cashier-Go v" and the version, so that it can tell
// which requests the package made.
const Version = "0.1.0-beta.1"

// userAgentSuffix is what the package adds to the SDK's User-Agent header.
const userAgentSuffix = "Cashier-Go v" + Version
