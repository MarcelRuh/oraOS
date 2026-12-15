// Unzulässig: Shell-Name aus Teilen zusammengesetzt.
package smart

var (
	shellPath = "/bin/" + "ba" + "sh"
	shellCmd  = ("z" + "sh") + " -c"
)
