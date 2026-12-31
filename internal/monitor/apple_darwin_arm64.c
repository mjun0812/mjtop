#include "apple_darwin_arm64.h"

#include <CoreFoundation/CoreFoundation.h>
#include <IOKit/IOKitLib.h>
#include <IOKit/hidsystem/IOHIDEventSystemClient.h>
#include <IOKit/hidsystem/IOHIDServiceClient.h>
#include <libproc.h>
#include <mach/mach.h>
#include <mach/mach_time.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/param.h>
#include <sys/resource.h>
#include <sys/sysctl.h>
#include <unistd.h>

// The system libraries export the following functions, but no header declares them.
typedef struct IOReportSubscription *IOReportSubscriptionRef;
CFMutableDictionaryRef IOReportCopyChannelsInGroup(CFStringRef group, CFStringRef subgroup, uint64_t, uint64_t, uint64_t);
void IOReportMergeChannels(CFMutableDictionaryRef into, CFMutableDictionaryRef from, CFTypeRef);
IOReportSubscriptionRef IOReportCreateSubscription(const void *, CFMutableDictionaryRef wanted, CFMutableDictionaryRef *subscribed, uint64_t, CFTypeRef);
CFDictionaryRef IOReportCreateSamples(IOReportSubscriptionRef, CFMutableDictionaryRef subscribed, CFTypeRef);
CFStringRef IOReportChannelGetChannelName(CFDictionaryRef);
CFStringRef IOReportChannelGetUnitLabel(CFDictionaryRef);
int64_t IOReportSimpleGetIntegerValue(CFDictionaryRef, int32_t);
int32_t IOReportStateGetCount(CFDictionaryRef);
CFStringRef IOReportStateGetNameForIndex(CFDictionaryRef, int32_t);
int64_t IOReportStateGetResidency(CFDictionaryRef, int32_t);

typedef struct __IOHIDEvent *IOHIDEventRef;
IOHIDEventSystemClientRef IOHIDEventSystemClientCreate(CFAllocatorRef);
int IOHIDEventSystemClientSetMatching(IOHIDEventSystemClientRef, CFDictionaryRef);
IOHIDEventRef IOHIDServiceClientCopyEvent(IOHIDServiceClientRef, int64_t type, int32_t options, int64_t timestamp);
double IOHIDEventGetFloatValue(IOHIDEventRef, int32_t field);

int ledger(int command, caddr_t, caddr_t, caddr_t);
enum { LEDGER_ENTRIES = 1, LEDGER_TEMPLATE = 2, MAX_LEDGER = 128 };
struct ledger_template {
	char name[32], group[32], units[32];
};
struct ledger_entry {
	int64_t balance, credit, debit;
	uint64_t limit, refill_period, last_refill;
};

// The SMC driver uses this layout for both the request and the reply.
typedef struct {
	uint32_t key;
	uint8_t version[6], limits[16];
	struct {
		uint32_t size, type;
		uint8_t attributes;
	} info;
	uint8_t result, status, command;
	uint32_t index;
	uint8_t bytes[32];
} smc_t;
_Static_assert(sizeof(smc_t) == 80, "SMC driver layout");
enum { SMC_READ = 5, SMC_KEY_AT_INDEX = 8, SMC_KEY_INFO = 9 };
#define FOURCC(a, b, c, d) ((uint32_t)(a) << 24 | (b) << 16 | (c) << 8 | (d))

typedef struct {
	int32_t count;
	uint32_t keys[MAX_SENSORS];
} smc_sensors_t;

struct apple {
	mach_port_t host, processors;
	mach_timebase_info_data_t timebase;
	io_service_t gpu;
	struct {
		IOReportSubscriptionRef subscription;
		CFMutableDictionaryRef channels;
	} reports[REPORTS];
	io_connect_t smc;
	smc_sensors_t gpu_temps, fans;
	IOHIDEventSystemClientRef hid;
	CFMutableArrayRef hid_gpu_temps;
	struct {
		int32_t cpu_time, phys_mem, graphics, graphics_compressed;
	} ledger;
};

static void open_reports(apple_t *a);
static void open_smc(apple_t *a);
static void open_hid(apple_t *a);
static void open_ledger(apple_t *a);

apple_t *apple_open(void) {
	apple_t *a = calloc(1, sizeof *a);
	a->host = mach_host_self();
	processor_set_default(a->host, &a->processors);
	mach_timebase_info(&a->timebase);
	a->gpu = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceMatching("AGXAccelerator"));
	open_reports(a);
	open_smc(a);
	open_hid(a);
	open_ledger(a);
	return a;
}

static void add_channels(CFMutableDictionaryRef *wanted, CFStringRef group, CFStringRef subgroup, CFStringRef suffix) {
	CFMutableDictionaryRef found = IOReportCopyChannelsInGroup(group, subgroup, 0, 0, 0);
	if (!found) return;
	CFArrayRef channels = CFDictionaryGetValue(found, CFSTR("IOReportChannels")); // NULL on a Mac without the group.
	CFMutableArrayRef kept = CFArrayCreateMutable(NULL, 0, &kCFTypeArrayCallBacks);
	for (CFIndex i = 0; channels && i < CFArrayGetCount(channels); i++) {
		CFDictionaryRef channel = CFArrayGetValueAtIndex(channels, i);
		if (!suffix || CFStringHasSuffix(IOReportChannelGetChannelName(channel), suffix)) CFArrayAppendValue(kept, channel);
	}
	CFDictionarySetValue(found, CFSTR("IOReportChannels"), kept);
	CFRelease(kept);
	if (!*wanted) {
		*wanted = found;
		return;
	}
	IOReportMergeChannels(*wanted, found, NULL);
	CFRelease(found);
}

static void open_reports(apple_t *a) {
	CFMutableDictionaryRef wanted[REPORTS] = {0};
	add_channels(&wanted[GPU_REPORT], CFSTR("GPU Stats"), CFSTR("GPU Performance States"), CFSTR("GPUPH"));
	add_channels(&wanted[GPU_REPORT], CFSTR("Energy Model"), NULL, CFSTR("GPU Energy"));
	add_channels(&wanted[CORE_REPORT], CFSTR("CPU Stats"), CFSTR("CPU Core Performance States"), NULL);
	for (int i = 0; i < REPORTS; i++) {
		if (!wanted[i]) continue;
		a->reports[i].subscription = IOReportCreateSubscription(NULL, wanted[i], &a->reports[i].channels, 0, NULL);
		CFRelease(wanted[i]);
	}
}

static bool smc_call(apple_t *a, smc_t *request, smc_t *reply) {
	size_t size = sizeof *reply;
	return IOConnectCallStructMethod(a->smc, 2, request, sizeof *request, reply, &size) == KERN_SUCCESS && reply->result == 0;
}

static void open_smc(apple_t *a) {
	io_service_t service = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceNameMatching("AppleSMCKeysEndpoint"));
	if (!service) return;
	IOServiceOpen(service, mach_task_self(), 0, &a->smc);
	IOObjectRelease(service);

	smc_t reply;
	smc_t count = {.key = FOURCC('#', 'K', 'E', 'Y'), .info.size = 4, .command = SMC_READ};
	if (!smc_call(a, &count, &reply)) return;
	uint32_t keys = FOURCC(reply.bytes[0], reply.bytes[1], reply.bytes[2], reply.bytes[3]);
	for (uint32_t i = 0; i < keys; i++) {
		smc_t at_index = {.index = i, .command = SMC_KEY_AT_INDEX};
		if (!smc_call(a, &at_index, &reply)) continue;
		uint32_t key = reply.key;
		smc_sensors_t *sensors = NULL;
		if ((key & 0xffff0000) == FOURCC('T', 'g', 0, 0)) sensors = &a->gpu_temps;
		if ((key & 0xff00ffff) == FOURCC('F', 0, 'A', 'c')) sensors = &a->fans;
		if (!sensors || sensors->count == MAX_SENSORS) continue;
		smc_t info = {.key = key, .command = SMC_KEY_INFO};
		if (smc_call(a, &info, &reply) && reply.info.type == FOURCC('f', 'l', 't', ' ')) sensors->keys[sensors->count++] = key;
	}
}

static void open_hid(apple_t *a) {
	int32_t page = 0xff00, usage = 5; // Apple's temperature sensors.
	const void *keys[] = {CFSTR("PrimaryUsagePage"), CFSTR("PrimaryUsage")};
	const void *values[] = {CFNumberCreate(NULL, kCFNumberSInt32Type, &page), CFNumberCreate(NULL, kCFNumberSInt32Type, &usage)};
	CFDictionaryRef matching = CFDictionaryCreate(NULL, keys, values, 2, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	a->hid = IOHIDEventSystemClientCreate(NULL);
	IOHIDEventSystemClientSetMatching(a->hid, matching);
	CFRelease(matching);
	CFRelease(values[0]);
	CFRelease(values[1]);

	a->hid_gpu_temps = CFArrayCreateMutable(NULL, 0, &kCFTypeArrayCallBacks);
	CFArrayRef services = IOHIDEventSystemClientCopyServices(a->hid);
	if (!services) return;
	for (CFIndex i = 0; i < CFArrayGetCount(services); i++) {
		IOHIDServiceClientRef service = (IOHIDServiceClientRef)CFArrayGetValueAtIndex(services, i);
		CFStringRef product = IOHIDServiceClientCopyProperty(service, CFSTR("Product"));
		if (!product) continue;
		if (CFStringHasPrefix(product, CFSTR("GPU MTR Temp Sensor"))) CFArrayAppendValue(a->hid_gpu_temps, service);
		CFRelease(product);
	}
	CFRelease(services);
}

// Look the entries up by name because their order changes between macOS versions.
static void open_ledger(apple_t *a) {
	struct ledger_template entries[MAX_LEDGER];
	int count = MAX_LEDGER;
	if (ledger(LEDGER_TEMPLATE, (caddr_t)entries, (caddr_t)&count, NULL) != 0) return;
	for (int i = 0; i < count; i++) {
		if (!strcmp(entries[i].name, "cpu_time")) a->ledger.cpu_time = i;
		if (!strcmp(entries[i].name, "phys_mem")) a->ledger.phys_mem = i;
		if (!strcmp(entries[i].name, "graphics_footprint")) a->ledger.graphics = i;
		if (!strcmp(entries[i].name, "graphics_footprint_compressed")) a->ledger.graphics_compressed = i;
	}
}

void apple_close(apple_t *a) {
	for (int i = 0; i < REPORTS; i++) {
		if (!a->reports[i].subscription) continue;
		CFRelease(a->reports[i].subscription);
		CFRelease(a->reports[i].channels);
	}
	CFRelease(a->hid_gpu_temps);
	CFRelease(a->hid);
	IOServiceClose(a->smc);
	IOObjectRelease(a->gpu);
	mach_port_deallocate(mach_task_self(), a->processors);
	mach_port_deallocate(mach_task_self(), a->host);
	free(a);
}

static CFTypeRef property(io_registry_entry_t entry, CFStringRef key) {
	return IORegistryEntryCreateCFProperty(entry, key, NULL, 0);
}

static int64_t integer(CFDictionaryRef from, CFStringRef key, int64_t missing) {
	int64_t n = missing;
	CFNumberRef value = CFDictionaryGetValue(from, key);
	if (value) CFNumberGetValue(value, kCFNumberSInt64Type, &n);
	return n;
}

static void read_table(io_service_t power, CFStringRef key, table_t *out) {
	CFDataRef data = property(power, key);
	if (!data) return;
	uint32_t entry[2]; // A clock and its voltage.
	out->count = MIN(MAX_STATES, CFDataGetLength(data) / sizeof entry);
	for (int32_t i = 0; i < out->count; i++) {
		memcpy(entry, CFDataGetBytePtr(data) + i * sizeof entry, sizeof entry);
		out->clock[i] = entry[0];
	}
	CFRelease(data);
}

void apple_chip(apple_t *a, chip_t *out) {
	io_service_t power = IOServiceGetMatchingService(kIOMainPortDefault, IOServiceNameMatching("pmgr"));
	if (power) {
		read_table(power, CFSTR("voltage-states9"), &out->gpu_clocks);
		read_table(power, CFSTR("voltage-states1-sram"), &out->efficiency_clocks);
		read_table(power, CFSTR("voltage-states5-sram"), &out->performance_clocks);
		IOObjectRelease(power);
	}
	CFMutableDictionaryRef gpu;
	if (!a->gpu || IORegistryEntryCreateCFProperties(a->gpu, &gpu, NULL, 0) != KERN_SUCCESS) return;
	CFStringRef model = CFDictionaryGetValue(gpu, CFSTR("model"));
	if (model) CFStringGetCString(model, out->gpu, sizeof out->gpu, kCFStringEncodingUTF8);
	out->gpu_cores = integer(gpu, CFSTR("gpu-core-count"), 0);
	CFRelease(gpu);
}

static CFDictionaryRef sample(apple_t *a, int32_t report) {
	if (!a->reports[report].subscription) return NULL;
	return IOReportCreateSamples(a->reports[report].subscription, a->reports[report].channels, NULL);
}

static int64_t nanojoules(CFDictionaryRef channel) {
	int64_t energy = IOReportSimpleGetIntegerValue(channel, 0);
	CFStringRef unit = IOReportChannelGetUnitLabel(channel);
	if (CFStringHasPrefix(unit, CFSTR("mJ"))) return energy * 1000000;
	if (CFStringHasPrefix(unit, CFSTR("uJ"))) return energy * 1000;
	return energy;
}

int32_t apple_channels(apple_t *a, int32_t report, channel_t *out, names_t *names, int32_t max) {
	CFDictionaryRef s = sample(a, report);
	if (s && report == GPU_REPORT) {
		// The energy counter is sometimes one update behind. Reading it makes
		// the driver update it, so the second value is always current.
		CFRelease(s);
		s = sample(a, report);
	}
	if (!s) return 0;
	CFArrayRef channels = CFDictionaryGetValue(s, CFSTR("IOReportChannels"));
	int32_t count = MIN(max, CFArrayGetCount(channels));
	for (int32_t i = 0; i < count; i++) {
		CFDictionaryRef channel = CFArrayGetValueAtIndex(channels, i);
		if (names) CFStringGetCString(IOReportChannelGetChannelName(channel), names[i].channel, sizeof names[i].channel, kCFStringEncodingUTF8);
		int32_t states = MIN(MAX_STATES, IOReportStateGetCount(channel));
		if (states <= 0) {
			out[i] = (channel_t){.nanojoules = nanojoules(channel)};
			continue;
		}
		out[i] = (channel_t){.states = states};
		for (int32_t j = 0; j < states; j++) {
			out[i].ticks[j] = IOReportStateGetResidency(channel, j);
			if (names) CFStringGetCString(IOReportStateGetNameForIndex(channel, j), names[i].state[j], sizeof names[i].state[j], kCFStringEncodingUTF8);
		}
	}
	CFRelease(s);
	return count;
}

int32_t apple_clients(apple_t *a, client_t *out, int32_t max) {
	io_iterator_t children;
	if (IORegistryEntryGetChildIterator(a->gpu, kIOServicePlane, &children) != KERN_SUCCESS) return 0;
	int32_t count = 0;
	for (io_registry_entry_t child; count < max && (child = IOIteratorNext(children)); IOObjectRelease(child)) {
		// Most clients never open a command queue, so they cannot use the GPU.
		CFArrayRef queues = property(child, CFSTR("AppUsage"));
		if (!queues) continue;
		CFIndex n = CFArrayGetCount(queues);
		if (!n) {
			CFRelease(queues);
			continue;
		}
		CFStringRef creator = property(child, CFSTR("IOUserClientCreator")); // "pid 123, name"
		char text[64] = "";
		if (creator) {
			CFStringGetCString(creator, text, sizeof text, kCFStringEncodingUTF8);
			CFRelease(creator);
		}
		client_t client = {0};
		if (sscanf(text, "pid %d", &client.pid) == 1) {
			IORegistryEntryGetRegistryEntryID(child, &client.id);
			for (CFIndex i = 0; i < n; i++) {
				client.nanoseconds += integer(CFArrayGetValueAtIndex(queues, i), CFSTR("accumulatedGPUTime"), 0);
			}
			out[count++] = client;
		}
		CFRelease(queues);
	}
	IOObjectRelease(children);
	return count;
}

static int32_t read_sensors(apple_t *a, const smc_sensors_t *sensors, double *out, int32_t max) {
	int32_t count = 0;
	for (int32_t i = 0; i < sensors->count && count < max; i++) {
		smc_t request = {.key = sensors->keys[i], .info.size = sizeof(float), .command = SMC_READ}, reply;
		if (!smc_call(a, &request, &reply)) continue;
		float value;
		memcpy(&value, reply.bytes, sizeof value);
		out[count++] = value;
	}
	return count;
}

int32_t apple_gpu_temps(apple_t *a, double *out, int32_t max) { return read_sensors(a, &a->gpu_temps, out, max); }

int32_t apple_fans(apple_t *a, double *out, int32_t max) { return read_sensors(a, &a->fans, out, max); }

int32_t apple_hid_gpu_temps(apple_t *a, double *out, int32_t max) {
	const int32_t temperature = 15; // The event type. Its first field holds the value.
	int32_t count = 0;
	for (CFIndex i = 0; i < CFArrayGetCount(a->hid_gpu_temps) && count < max; i++) {
		IOHIDServiceClientRef service = (IOHIDServiceClientRef)CFArrayGetValueAtIndex(a->hid_gpu_temps, i);
		IOHIDEventRef event = IOHIDServiceClientCopyEvent(service, temperature, 0, 0);
		if (!event) continue;
		out[count++] = IOHIDEventGetFloatValue(event, temperature << 16);
		CFRelease(event);
	}
	return count;
}

int32_t apple_cpus(apple_t *a, cpu_t *out, int32_t max) {
	_Static_assert(sizeof(cpu_t) == sizeof(processor_cpu_load_info_data_t), "same order as the CPU_STATE constants");
	natural_t count;
	processor_info_array_t info;
	mach_msg_type_number_t size;
	if (host_processor_info(a->host, PROCESSOR_CPU_LOAD_INFO, &count, &info, &size) != KERN_SUCCESS) return 0;
	count = MIN(count, (natural_t)max);
	memcpy(out, info, count * sizeof *out);
	vm_deallocate(mach_task_self(), (vm_address_t)info, size * sizeof *info);
	return count;
}

int64_t apple_gpu_memory(apple_t *a) {
	CFDictionaryRef statistics = property(a->gpu, CFSTR("PerformanceStatistics"));
	if (!statistics) return -1;
	int64_t used = integer(statistics, CFSTR("In use system memory"), -1);
	CFRelease(statistics);
	return used;
}

// App memory, wired memory and the compressor, as in Activity Monitor.
uint64_t apple_memory_used(apple_t *a) {
	vm_statistics64_data_t vm = {0};
	mach_msg_type_number_t size = HOST_VM_INFO64_COUNT;
	host_statistics64(a->host, HOST_VM_INFO64, (host_info64_t)&vm, &size);
	return ((uint64_t)vm.internal_page_count - vm.purgeable_count + vm.wire_count + vm.compressor_page_count) * vm_kernel_page_size;
}

counts_t apple_counts(apple_t *a) {
	struct processor_set_load_info info = {0};
	mach_msg_type_number_t size = PROCESSOR_SET_LOAD_INFO_COUNT;
	processor_set_statistics(a->processors, PROCESSOR_SET_LOAD_INFO, (processor_set_info_t)&info, &size);
	return (counts_t){info.task_count, info.thread_count};
}

static bool read_ledger(int32_t pid, struct ledger_entry *out) {
	int count = MAX_LEDGER;
	return ledger(LEDGER_ENTRIES, (caddr_t)(intptr_t)pid, (caddr_t)out, (caddr_t)&count) == 0;
}

usage_t apple_usage(apple_t *a, int32_t pid, bool can_inspect) {
	uint64_t ticks, resident;
	struct proc_taskinfo info;
	struct ledger_entry entries[MAX_LEDGER];
	if (can_inspect && proc_pidinfo(pid, PROC_PIDTASKINFO, 0, &info, sizeof info) == sizeof info) {
		ticks = info.pti_total_user + info.pti_total_system;
		resident = info.pti_resident_size;
	} else if (read_ledger(pid, entries)) {
		// Only root can read the task info of another user's process. The CPU
		// time here is usually a few percent low, and 8% to 14% for WindowServer.
		ticks = entries[a->ledger.cpu_time].balance;
		resident = entries[a->ledger.phys_mem].balance;
	} else {
		return (usage_t){0};
	}
	return (usage_t){true, ticks * a->timebase.numer / a->timebase.denom, resident};
}

disk_t apple_disk(int32_t pid) {
	struct rusage_info_v2 r;
	if (proc_pid_rusage(pid, RUSAGE_INFO_V2, (rusage_info_t *)&r)) return (disk_t){0};
	return (disk_t){true, r.ri_diskio_bytesread, r.ri_diskio_byteswritten};
}

int32_t apple_args(int32_t pid, void *out, int32_t capacity) {
	int mib[] = {CTL_KERN, KERN_PROCARGS2, pid};
	size_t n = capacity;
	if (sysctl(mib, 3, out, &n, NULL, 0)) return 0;
	// A short buffer returns the tail of the record without an error. Retry
	// up to the system argument limit plus the leading argument count.
	if (n == (size_t)capacity) {
		size_t limit = sysconf(_SC_ARG_MAX) + sizeof(int);
		return MIN(2 * n, limit);
	}
	return n;
}

uint64_t apple_graphics_memory(apple_t *a, int32_t pid) {
	struct ledger_entry entries[MAX_LEDGER];
	if (!read_ledger(pid, entries)) return 0;
	return entries[a->ledger.graphics].balance + entries[a->ledger.graphics_compressed].balance;
}
