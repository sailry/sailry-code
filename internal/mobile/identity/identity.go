// Package identity holds the mobile distribution metadata checked against mygo.json.
package identity

const Build = 72

// Distribution builds opt in only when packaging with the production identity.
var channel = "preview"

func Preview() bool { return channel != "distribution" }
