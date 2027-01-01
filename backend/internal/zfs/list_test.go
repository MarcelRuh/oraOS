package zfs

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func BenchmarkDatasetList(b *testing.B) {
	var payload strings.Builder
	payload.WriteString(`{"output_version":{},"datasets":{`)
	for i := range 300 {
		if i > 0 {
			payload.WriteByte(',')
		}
		fmt.Fprintf(&payload, `"tank/d%d":{"name":"tank/d%d","pool":"tank","properties":{"used":{"value":100},"available":{"value":10000},"mountpoint":{"value":"/tank/d%d"},"mounted":{"value":"yes"},"compression":{"value":"lz4"},"compressratio":{"value":"1.45x"},"org.oraos:managed":{"value":"yes"},"org.oraos:kind":{"value":"folder"}}}`, i, i, i)
	}
	payload.WriteString("}}")
	data := []byte(payload.String())
	b.ReportAllocs()
	for b.Loop() {
		ds, err := ParseDatasets(data)
		if err != nil || len(ds) != 300 || !ds[0].Managed {
			b.Fatal(err)
		}
	}
}

func TestDatasetPropertyText(t *testing.T) {
	ds, err := ParseDatasets([]byte(`{"output_version":{},"datasets":{"tank/one":{"properties":{"mountpoint":{"value":"/tank/Grüße\u0020\uD83C\uDFB5\/\\"},"ORG.ORAOS:MANAGED":{"value":"yes"},"compression":{"value":"zstd"},"quota":{"value":null}}}}}`))
	if err != nil || len(ds) != 1 || ds[0].Mountpoint != "/tank/Grüße 🎵/\\" || ds[0].Managed || ds[0].Compression != "zstd" || ds[0].QuotaBytes != 0 {
		t.Fatalf("%+v %v", ds, err)
	}
}

func TestDatasetNumberBounds(t *testing.T) {
	ds, err := ParseDatasets([]byte(`{"output_version":{},"datasets":{"tank/one":{"properties":{
		"used":{"value":"18446744073709551616"},"available":{"value":"18446744073709551615"},
		"quota":{"value":"Inf"},"compressratio":{"value":"+Infx"}
	}}}}`))
	if err != nil || len(ds) != 1 {
		t.Fatalf("Dataset: %+v %v", ds, err)
	}
	if _, err := json.Marshal(ds); err != nil {
		t.Errorf("Dataset nicht als JSON lesbar: %v", err)
	}
	if ds[0].UsedBytes != 0 || ds[0].AvailBytes != ^uint64(0) || ds[0].QuotaBytes != 0 || ds[0].CompressRatio != 0 {
		t.Errorf("Grenzwerte: %+v", ds[0])
	}
}
