// Counters and sensors that macOS offers to every user on Apple Silicon.
// Counters are cumulative and sensor readings unfiltered. Go interprets both.

#include <stdbool.h>
#include <stdint.h>

#define MAX_CHANNELS 128
#define MAX_STATES 32
#define MAX_SENSORS 64
#define MAX_CLIENTS 1024
#define MAX_CPUS 128

typedef struct apple apple_t;

// Clocks in Hz or kHz, slowest first. The first one can be zero.
typedef struct {
	int32_t count;
	uint32_t clock[MAX_STATES];
} table_t;

typedef struct {
	char gpu[64]; // Empty without an Apple GPU, as in a virtual machine.
	int32_t gpu_cores;
	table_t gpu_clocks, efficiency_clocks, performance_clocks;
} chip_t;

enum { GPU_REPORT, CORE_REPORT, REPORTS };

// The time spent in each state, or the energy used if there are no states.
typedef struct {
	int32_t states;
	int64_t ticks[MAX_STATES];
	int64_t nanojoules;
} channel_t;

typedef struct {
	char channel[32];
	char state[MAX_STATES][16];
} names_t;

// A process's connection to the GPU driver.
typedef struct {
	uint64_t id;
	int64_t nanoseconds; // GPU time of the command queues that are still open.
	int32_t pid;
} client_t;

typedef struct {
	uint32_t user, system, idle, nice;
} cpu_t;

typedef struct {
	int32_t tasks, threads;
} counts_t;

typedef struct {
	bool ok;
	uint64_t cpu_nanoseconds, resident;
} usage_t;

typedef struct {
	bool ok;
	uint64_t read, written;
} disk_t;

disk_t apple_disk(int32_t pid);
apple_t *apple_open(void);
void apple_close(apple_t *a);
void apple_chip(apple_t *a, chip_t *out);

// These return the number of elements written, at most max.
int32_t apple_channels(apple_t *a, int32_t report, channel_t *out, names_t *names, int32_t max); // Names are optional.
int32_t apple_clients(apple_t *a, client_t *out, int32_t max);
int32_t apple_gpu_temps(apple_t *a, double *out, int32_t max);
int32_t apple_hid_gpu_temps(apple_t *a, double *out, int32_t max);
int32_t apple_fans(apple_t *a, double *out, int32_t max);
int32_t apple_cpus(apple_t *a, cpu_t *out, int32_t max);

int64_t apple_gpu_memory(apple_t *a); // -1 if unknown.
uint64_t apple_memory_used(apple_t *a);
counts_t apple_counts(apple_t *a);
usage_t apple_usage(apple_t *a, int32_t pid, bool can_inspect);
// Returns the bytes written or a larger capacity to retry with.
int32_t apple_args(int32_t pid, void *out, int32_t capacity);
uint64_t apple_graphics_memory(apple_t *a, int32_t pid);
