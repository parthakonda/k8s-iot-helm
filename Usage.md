# This is usage interface for writing an agent

## Step - 1

### Define Your Workload (Analogy of K8)
protocol: Database
- CreateAPI
- ReadAPI
- UpdateAPI
- DeleteAPI
- CrudAPI

protocol: Telnet
- Read
- Write

protocol: Modbus
- DiscreteInput
- Coil
- InputRegister
- HoldingRegister
- ExtendedRegister

Example:
```
{
    "apiVersion": "v1",
    "protocol": "Telnet",
    "Kind": "Read",
    "metadata": {
        "name": "deviceinfo"
    },
    "spec": {
        "name": "deviceinfo",
        "command": {
            "value": "I1 {{ .Values.params }}",
            "successStatus": "",
            "errorStatus": ""
        },
        "params": "0"
    }
}
```


## Step - 2

### Link it with service to expose it as api
```
{
  "openapi": "3.0.0",
  "servers": [],
  "info": {
    "version": "1.0.0",
    "title": "agent api",
    "description": "The api agent"
  },
  "paths": {
    "/api/v1/balance/telnet/heartbeat": {
      "get": {
        "tags": ["heartbeat"],
        "summary": "blank",
        "operationId": "balance-telnet-heartbeat",
        "description": "balance-telnet-heartbeat\n",
        "spec": {
          "matchLabel": "deviceInfo"
        },
        "responses": {
          "200": {
            "description": "connect api result.",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "items": {
                    "$ref": "#/components/schemas/heartbeat"
                  }
                }
              }
            }
          },
          "400": {
            "description": "bad input parameter"
          },
          "500": {
            "description": "Internal Server Error"
          }
        }
      }
    }
  },
  "components": {
    "schemas": {
      "heartbeat": {
        "type": "object",
        "properties": {
          "status": {
            "type": "string"
          }
        }
      }
    }
  }
}
```

Note that, 

```
"spec": {
          "matchLabel": "deviceInfo"
        },
```

The value matchLabel should be same as your metadata.name of your workload.