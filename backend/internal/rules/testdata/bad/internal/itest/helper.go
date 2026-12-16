// Unzulässig: keine Testdatei – die Ausnahme gilt nur für *_test.go.
package itest

import "os/exec"

func zpoolList() ([]byte, error) { return exec.Command("/usr/sbin/zpool", "list").Output() }
