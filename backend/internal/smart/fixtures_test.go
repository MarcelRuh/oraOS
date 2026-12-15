package smart

// Ausgaben von `smartctl --json=c --all --nocheck=standby` im Format von
// smartmontools 7.x, auf die bewerteten Felder gekürzt.

const ataOK = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":0},
 "device":{"name":"/dev/disk/by-id/ata-WDC_WD40EFRX-68N32N0_WD-AAA111","type":"sat","protocol":"ATA"},
 "model_name":"WDC WD40EFRX-68N32N0","serial_number":"WD-AAA111","firmware_version":"82.00A82",
 "user_capacity":{"blocks":7814037168,"bytes":4000787030016},
 "rotation_rate":5400,
 "smart_support":{"available":true,"enabled":true},
 "smart_status":{"passed":true},
 "ata_smart_attributes":{"revision":16,"table":[
  {"id":1,"name":"Raw_Read_Error_Rate","value":200,"worst":200,"thresh":51,"when_failed":"","flags":{"value":47,"prefailure":true},"raw":{"value":0,"string":"0"}},
  {"id":5,"name":"Reallocated_Sector_Ct","value":200,"worst":200,"thresh":140,"when_failed":"","flags":{"value":51,"prefailure":true},"raw":{"value":0,"string":"0"}},
  {"id":9,"name":"Power_On_Hours","value":71,"worst":71,"thresh":0,"when_failed":"","flags":{"value":50,"prefailure":false},"raw":{"value":21345,"string":"21345"}},
  {"id":194,"name":"Temperature_Celsius","value":116,"worst":103,"thresh":0,"when_failed":"","flags":{"value":34,"prefailure":false},"raw":{"value":34,"string":"34"}},
  {"id":197,"name":"Current_Pending_Sector","value":200,"worst":200,"thresh":0,"when_failed":"","flags":{"value":50,"prefailure":false},"raw":{"value":0,"string":"0"}},
  {"id":198,"name":"Offline_Uncorrectable","value":100,"worst":253,"thresh":0,"when_failed":"","flags":{"value":48,"prefailure":false},"raw":{"value":0,"string":"0"}},
  {"id":199,"name":"UDMA_CRC_Error_Count","value":200,"worst":200,"thresh":0,"when_failed":"","flags":{"value":50,"prefailure":false},"raw":{"value":0,"string":"0"}}
 ]},
 "power_on_time":{"hours":21345},
 "power_cycle_count":57,
 "temperature":{"current":34},
 "ata_smart_self_test_log":{"standard":{"revision":1,"count":2,"error_count_total":0,"error_count_outdated":0}}
}`

// Defekte und wartende Sektoren, CRC-Fehler, Fehlerprotokoll (Bit 6).
const ataPending = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":64},
 "device":{"protocol":"ATA"},
 "model_name":"ST4000VN008-2DR166","serial_number":"ZDH1BBB2",
 "rotation_rate":5980,
 "smart_support":{"available":true,"enabled":true},
 "smart_status":{"passed":true},
 "ata_smart_attributes":{"table":[
  {"id":5,"name":"Reallocated_Sector_Ct","value":100,"worst":100,"thresh":10,"when_failed":"","flags":{"prefailure":true},"raw":{"value":8,"string":"8"}},
  {"id":197,"name":"Current_Pending_Sector","value":100,"worst":100,"thresh":0,"when_failed":"","flags":{"prefailure":false},"raw":{"value":2,"string":"2"}},
  {"id":199,"name":"UDMA_CRC_Error_Count","value":200,"worst":200,"thresh":0,"when_failed":"","flags":{"prefailure":false},"raw":{"value":3,"string":"3"}}
 ]},
 "temperature":{"current":38}
}`

// Platte meldet selbst den Ausfall (Bit 3 + Bit 4).
const ataFailing = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":24},
 "device":{"protocol":"ATA"},
 "model_name":"ST2000DM001","serial_number":"Z1E0CCC3",
 "rotation_rate":7200,
 "smart_support":{"available":true,"enabled":true},
 "smart_status":{"passed":false},
 "ata_smart_attributes":{"table":[
  {"id":5,"name":"Reallocated_Sector_Ct","value":3,"worst":3,"thresh":36,"when_failed":"now","flags":{"prefailure":true},"raw":{"value":4024,"string":"4024"}}
 ]}
}`

// Wert war früher unter der Grenze (Bit 5), Selbsttest fehlgeschlagen.
const ataPastSelftest = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":32},
 "device":{"protocol":"ATA"},
 "rotation_rate":7200,
 "smart_support":{"available":true,"enabled":true},
 "smart_status":{"passed":true},
 "ata_smart_attributes":{"table":[
  {"id":3,"name":"Spin_Up_Time","value":90,"worst":20,"thresh":21,"when_failed":"past","flags":{"prefailure":true},"raw":{"value":0,"string":"0"}}
 ]},
 "ata_smart_self_test_log":{"standard":{"count":3,"error_count_total":2,"error_count_outdated":1}}
}`

const nvmeOK = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":0},
 "device":{"name":"/dev/disk/by-id/nvme-Samsung_SSD_980_1TB_S5GXNF0R123456","type":"nvme","protocol":"NVMe"},
 "model_name":"Samsung SSD 980 1TB","serial_number":"S5GXNF0R123456","firmware_version":"3B4QFXO7",
 "smart_support":{"available":true,"enabled":true},
 "smart_status":{"passed":true,"nvme":{"value":0}},
 "nvme_smart_health_information_log":{"critical_warning":0,"temperature":41,"available_spare":100,"available_spare_threshold":10,"percentage_used":3,"media_errors":0,"num_err_log_entries":12,"power_on_hours":5021,"power_cycles":310},
 "temperature":{"current":41},
 "power_cycle_count":310,
 "power_on_time":{"hours":5021}
}`

// Reserve aufgebraucht + nur lesbar (critical_warning 0x09).
const nvmeCritical = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":8},
 "device":{"protocol":"NVMe"},
 "smart_status":{"passed":false,"nvme":{"value":9}},
 "nvme_smart_health_information_log":{"critical_warning":9,"temperature":50,"available_spare":2,"available_spare_threshold":10,"percentage_used":100,"media_errors":0}
}`

// Ohne Top-Level-Temperatur; verschlissen, Datenfehler.
const nvmeWorn = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":0},
 "device":{"protocol":"NVMe"},
 "smart_status":{"passed":true},
 "nvme_smart_health_information_log":{"critical_warning":0,"temperature":44,"percentage_used":93,"media_errors":2,"power_on_hours":30000,"power_cycles":12}
}`

const standby = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":2,"messages":[{"string":"Device is in STANDBY mode, exit(2)","severity":"information"}]},
 "device":{"name":"/dev/disk/by-id/ata-WDC_WD40EFRX-68N32N0_WD-AAA111","protocol":"ATA"}
}`

const virtio = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":1,"messages":[{"string":"/dev/disk/by-id/virtio-abc: Unable to detect device type","severity":"error"}]}
}`

const openFailed = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":2,"messages":[{"string":"Smartctl open device: /dev/sdz failed: No such device","severity":"error"}]}
}`

const noSMART = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":4},
 "device":{"protocol":"ATA"},
 "model_name":"Generic USB Stick",
 "smart_support":{"available":false}
}`

const smartOff = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":0},
 "device":{"protocol":"ATA"},
 "smart_support":{"available":true,"enabled":false}
}`

const qemuDisk = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":0},
 "device":{"protocol":"ATA"},
 "model_name":"QEMU HARDDISK","serial_number":"QM00005",
 "smart_support":{"available":true,"enabled":true},
 "smart_status":{"passed":true},
 "ata_smart_attributes":{"table":[
  {"id":1,"name":"Raw_Read_Error_Rate","value":100,"worst":100,"thresh":6,"when_failed":"","flags":{"prefailure":true},"raw":{"value":0,"string":"0"}}
 ]},
 "temperature":{"current":0}
}`

const scsiDefects = `{
 "json_format_version":[1,0],
 "smartctl":{"version":[7,4],"exit_status":0},
 "device":{"protocol":"SCSI"},
 "rotation_rate":7200,
 "smart_status":{"passed":true},
 "scsi_grown_defect_list":14,
 "temperature":{"current":56}
}`
