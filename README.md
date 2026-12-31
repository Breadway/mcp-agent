# mcp-agent

A small MCP server over SSE exposing shell and file tools on the host: `bash`, `read_file` and `write_file`. It listens on `127.0.0.1:3100` by default (`-addr` overrides).

## Build

```sh
go build -o mcp-agent .
./mcp-agent
```

## License

The project is licensed under the MIT License; see [LICENSE](LICENSE).

Third-party components and their licences are listed in [THIRD_PARTY.md](THIRD_PARTY.md).
