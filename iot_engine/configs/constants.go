package configs

// Request Methods
const GET = "get"
const POST = "post"
const PUT = "put"
const PATCH = "patch"
const DELETE = "delete"

// Protocol
const DATABASE_PROTOCOL = "database"
const TELNET_PROTOCOL = "telnet"
const MODBUS_PROTOCOL = "modbus"
const CORE_PROTOCOL = "core"

// Workload Kinds (database)
const CREATE_API_KIND = "createapi"
const READ_API_KIND = "readapi"
const UPDATE_API_KIND = "updateapi"
const DELETE_API_KIND = "deleteapi"
const CRUD_API_KIND = "crudapi"

// Workload Kinds (modbus)
const READ_COIL_KIND = "readcoil"
const READ_INPUT_REGISTER_KIND = "readinputregister"
const READ_HOLDING_REGISTER_KIND = "readholdingregister"
const WRITE_COIL_KIND = "writecoil"
const WRITE_HOLDING_REGISTER_KIND = "writeregister"
const MODBUS_ACTION = "modbusaction"

// Workload kinds (telnet)
const READ_KIND = "read"
const WRITE_KIND = "write"

// System cache keys
const ALL_SCHEMAS = "ALL_SCHEMAS"
const ALL_WORKLOADS = "ALL_WORKLOADS"

// Settings
const EnableModbus = true
const EnableTelnet = false
const EnableDatabase = false