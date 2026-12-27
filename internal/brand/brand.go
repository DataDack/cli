// Package brand names the command. Rename it here: the Makefile and the
// release config read the name from this file, and a test keeps them honest.
package brand

// Binary is the command people type.
const Binary = "ddc"

// OldBinary is what people typed before 0.3.0. Releases also hold archives under
// this name, which is what 0.2.0 looks for when it updates itself. The settings
// folder, the variables and the sign-in kept the product's name.
const OldBinary = "datadack"
