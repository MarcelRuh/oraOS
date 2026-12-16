// Package itest enthält die Integrationstests von oraOS. Sie laufen nur mit
// dem Build-Tag "integration" und nur in der Wegwerf-Test-VM
// (scripts/vm/oraos-itest.sh), nie auf einem echten System: Sie legen echte
// ZFS-Pools an und löschen Platten.
package itest
