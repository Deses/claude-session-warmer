// CLIProxyAPI native plugin C ABI, and the entry points in entry.c that wrap it.
#ifndef CLAUDE_SESSION_WARMER_ABI_H
#define CLAUDE_SESSION_WARMER_ABI_H

#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>

typedef struct {
	void* ptr;
	size_t len;
} cliproxy_buffer;

typedef int (*cliproxy_host_call_fn)(void*, const char*, const uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_host_free_fn)(void*, size_t);

typedef struct {
	uint32_t abi_version;
	void* host_ctx;
	cliproxy_host_call_fn call;
	cliproxy_host_free_fn free_buffer;
} cliproxy_host_api;

typedef int (*cliproxy_plugin_call_fn)(char*, uint8_t*, size_t, cliproxy_buffer*);
typedef void (*cliproxy_plugin_free_fn)(void*, size_t);
typedef void (*cliproxy_plugin_shutdown_fn)(void);

typedef struct {
	uint32_t abi_version;
	cliproxy_plugin_call_fn call;
	cliproxy_plugin_free_fn free_buffer;
	cliproxy_plugin_shutdown_fn shutdown;
} cliproxy_plugin_api;

#ifdef _WIN32
#define ENTRY_INTERNAL
#else
#define ENTRY_INTERNAL __attribute__((visibility("hidden")))
#endif

ENTRY_INTERNAL int entry_plugin_call(char* method, uint8_t* request, size_t request_len, cliproxy_buffer* response);
ENTRY_INTERNAL void entry_plugin_free(void* ptr, size_t len);
ENTRY_INTERNAL void entry_plugin_shutdown(void);
ENTRY_INTERNAL void entry_store_host(const cliproxy_host_api* host);
ENTRY_INTERNAL int entry_call_host(const char* method, const uint8_t* request, size_t request_len, cliproxy_buffer* response);
ENTRY_INTERNAL void entry_free_host_buffer(void* ptr, size_t len);

#endif
