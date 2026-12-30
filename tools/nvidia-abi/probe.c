// Compile once against each release's own headers. Emit variable dimensions
// and fail on changes to the fixed parts decoded by the Go collector.
#include <stddef.h>
#include <stdio.h>
#include <nv-ioctl.h>
#include <nvos.h>
#include <ctrl/ctrl0000/ctrl0000gpu.h>
#include <ctrl/ctrl0080/ctrl0080gpu.h>
#include <ctrl/ctrl2080/ctrl2080fb.h>
#include <ctrl/ctrl2080/ctrl2080bus.h>
#include <ctrl/ctrl2080/ctrl2080gpu.h>
#include <ctrl/ctrl2080/ctrl2080ecc.h>
#include <ctrl/ctrl2080/ctrl2080perf.h>
#include <ctrl/ctrl2080/ctrl2080clk.h>
#if __has_include(<ctrl/ctrl2080/ctrl2080thermal.h>)
#include <ctrl/ctrl2080/ctrl2080thermal.h>
#endif
#if __has_include(<class/cl00de.h>)
#include <class/cl00de.h>
#endif

#define CHECK(x) _Static_assert((x), #x)
#define OFFSET(type, field, offset) CHECK(offsetof(type, field) == (offset))
#define FIELD(name, value) printf(#name ": %u, ", (unsigned)(value))

int main(void) {
    CHECK(sizeof(void *) == 8 && sizeof(NvU64) == 8);
    CHECK(sizeof(nv_ioctl_card_info_t) == 72);
    OFFSET(nv_ioctl_card_info_t, minor_number, 56);
    CHECK(sizeof(NVOS21_PARAMETERS) == 32 && sizeof(NVOS54_PARAMETERS) == 32);
    CHECK(sizeof(NVOS33_PARAMETERS) == 48 && sizeof(NVOS34_PARAMETERS) == 32);
    CHECK(NV0000_CTRL_CMD_GPU_GET_ID_INFO_V2 == 0x205);
    CHECK(sizeof(NV0000_CTRL_GPU_GET_ID_INFO_V2_PARAMS) == 32);
    OFFSET(NV0000_CTRL_GPU_GET_ID_INFO_V2_PARAMS, deviceInstance, 8);
    OFFSET(NV0000_CTRL_GPU_GET_ID_INFO_V2_PARAMS, subDeviceInstance, 12);
    CHECK(NV0080_CTRL_CMD_GPU_GET_CLASSLIST == 0x800201);
    CHECK(sizeof(NV0080_CTRL_GPU_GET_CLASSLIST_PARAMS) == 16);
    OFFSET(NV0080_CTRL_GPU_GET_CLASSLIST_PARAMS, classList, 8);
    CHECK(NV2080_CTRL_CMD_FB_GET_INFO == 0x20801301);
    CHECK(sizeof(NV2080_CTRL_FB_GET_INFO_PARAMS) == 16);
    OFFSET(NV2080_CTRL_FB_GET_INFO_PARAMS, fbInfoList, 8);
    CHECK(NV2080_CTRL_CMD_BUS_GET_INFO == 0x20801802);
    CHECK(sizeof(NV2080_CTRL_BUS_GET_INFO_PARAMS) == 16);
    OFFSET(NV2080_CTRL_BUS_GET_INFO_PARAMS, busInfoList, 8);
    CHECK(NV2080_CTRL_CMD_BUS_GET_PEX_UTIL_COUNTERS == 0x20801819);
    CHECK(sizeof(NV2080_CTRL_BUS_GET_PEX_UTIL_COUNTERS_PARAMS) == 32);
    OFFSET(NV2080_CTRL_BUS_GET_PEX_UTIL_COUNTERS_PARAMS, pexCounters, 4);
    CHECK(NV2080_CTRL_CMD_GPU_QUERY_COMPUTE_MODE_RULES == 0x20800131);
    CHECK(sizeof(NV2080_CTRL_GPU_QUERY_COMPUTE_MODE_RULES_PARAMS) == 4);
#ifdef NV2080_CTRL_CMD_PERF_GET_CURRENT_PSTATE
    CHECK(NV2080_CTRL_CMD_PERF_GET_CURRENT_PSTATE == 0x20802068);
    CHECK(sizeof(NV2080_CTRL_PERF_GET_CURRENT_PSTATE_PARAMS) == 4);
    printf("pstate: true, ");
#endif
    typedef NV2080_CTRL_GPU_GET_NAME_STRING_PARAMS Name;
    CHECK(NV2080_CTRL_CMD_GPU_GET_NAME_STRING == 0x20800110);
    OFFSET(Name, gpuNameString.ascii, 4);
    CHECK(sizeof(((Name *)0)->gpuNameString.ascii) == 64);
    FIELD(nameSize, sizeof(Name));

    CHECK(NV2080_CTRL_CMD_GPU_GET_PIDS == 0x2080018d);
    CHECK(NV2080_CTRL_CMD_GPU_GET_PID_INFO == 0x2080018e);
    CHECK(sizeof(NV2080_CTRL_GPU_GET_PIDS_PARAMS) == 3812);
    OFFSET(NV2080_CTRL_GPU_GET_PIDS_PARAMS, pidTbl, 12);
    CHECK(sizeof(NV2080_CTRL_GPU_GET_PID_INFO_PARAMS) == 14408);
    OFFSET(NV2080_CTRL_GPU_GET_PID_INFO_PARAMS, pidInfoList, 8);
    CHECK(sizeof(NV2080_CTRL_GPU_PID_INFO) == 72);
    OFFSET(NV2080_CTRL_GPU_PID_INFO, result, 8);
    OFFSET(NV2080_CTRL_GPU_PID_INFO, data.vidMemUsage.memPrivate, 16);
    OFFSET(NV2080_CTRL_GPU_PID_INFO, data.vidMemUsage.memSharedOwned, 24);

    typedef NV2080_CTRL_PERF_GET_GPUMON_PERFMON_UTIL_SAMPLES_V2_PARAMS Perf;
    typedef NV2080_CTRL_PERF_GPUMON_PERFMON_UTIL_SAMPLE Sample;
    typedef NV2080_CTRL_PERF_GPUMON_ENGINE_UTIL_SAMPLE Engine;
    CHECK(NV2080_CTRL_CMD_PERF_GET_GPUMON_PERFMON_UTIL_SAMPLES_V2 == 0x20802096);
    OFFSET(Perf, type, 0);
    OFFSET(Perf, bufSize, 4);
    OFFSET(Perf, samples, 16);
    CHECK(sizeof(Perf) == 16 + sizeof(((Perf *)0)->samples));
    OFFSET(Sample, base.timeStamp, 0);
    OFFSET(Sample, fb, 8);
    OFFSET(Sample, gr, 8 + sizeof(Engine));
    OFFSET(Sample, nvenc, 8 + 2 * sizeof(Engine));
    OFFSET(Sample, nvdec, 8 + 3 * sizeof(Engine));
    OFFSET(Engine, util, 0);
    OFFSET(Engine, procId, 8);
    FIELD(samples, sizeof(((Perf *)0)->samples) / sizeof(Sample));
    FIELD(sampleSize, sizeof(Sample));
    FIELD(engineSize, sizeof(Engine));

    typedef NV2080_CTRL_GPU_QUERY_ECC_STATUS_PARAMS Status;
    typedef NV2080_CTRL_GPU_QUERY_ECC_UNIT_STATUS Unit;
    CHECK(NV2080_CTRL_CMD_GPU_QUERY_ECC_STATUS == 0x2080012f);
    CHECK(sizeof(Status) == NV2080_CTRL_GPU_ECC_UNIT_COUNT * 40 + 24);
    OFFSET(Status, units, 0);
    CHECK(sizeof(Unit) == 40);
    OFFSET(Unit, enabled, 0);
    OFFSET(Unit, supported, 2);
    FIELD(eccUnits, NV2080_CTRL_GPU_ECC_UNIT_COUNT);
#ifdef NV2080_CTRL_CMD_ECC_GET_VOLATILE_COUNTS
    typedef NV2080_CTRL_ECC_GET_VOLATILE_COUNTS_PARAMS Counts;
    CHECK(sizeof(Counts) == 40);
    OFFSET(Counts, sramUncParityUni, 8);
    OFFSET(Counts, sramUncSecDedUni, 16);
    OFFSET(Counts, dramUncTot, 32);
    printf("eccCommand: %#x, ", NV2080_CTRL_CMD_ECC_GET_VOLATILE_COUNTS);
#endif

#ifdef NV2080_CTRL_CMD_CLK_PMUMON_CLK_DOMAINS_GET_SAMPLES
    CHECK(NV2080_CTRL_CMD_CLK_PMUMON_CLK_DOMAINS_GET_SAMPLES == 0x20801037);
    CHECK(sizeof(NV2080_CTRL_CLK_PMUMON_CLK_DOMAINS_GET_SAMPLES_PARAMS) == 6024);
    typedef NV2080_CTRL_CLK_PMUMON_CLK_DOMAINS_GET_SAMPLES_PARAMS ClockSamples;
    OFFSET(ClockSamples, samples[0].gpcClkFreqKHz, 32);
    OFFSET(ClockSamples, samples[0].dramClkFreqKHz, 36);
    OFFSET(ClockSamples, samples[0].nvdClkFreqKHz, 40);
    printf("pmuClocks: true, ");
#endif
#ifdef NV2080_CTRL_CMD_THERMAL_SYSTEM_EXECUTE_V2
    CHECK(NV2080_CTRL_CMD_THERMAL_SYSTEM_EXECUTE_V2 == 0x20800513);
    CHECK(sizeof(NV2080_CTRL_THERMAL_SYSTEM_EXECUTE_V2_PARAMS) == 1432);
    printf("thermal: true, ");
#endif
#ifdef NV00DE_RUSD_POLL_POWER
    typedef NV00DE_SHARED_DATA Shared;
    CHECK(RM_USER_SHARED_DATA == 0xde && sizeof(NV00DE_ALLOC_PARAMETERS) == 8);
    OFFSET(NV00DE_ALLOC_PARAMETERS, polledDataMask, 0);
    CHECK(NV00DE_RUSD_POLL_POWER == 8);
    printf("\nshared: sharedLayout{");
    FIELD(size, sizeof(Shared));
#define RECORD(name, field, payload)                                      \
    CHECK(offsetof(Shared, field) % 8 == 0);                              \
    OFFSET(Shared, field.lastModifiedTimestamp, offsetof(Shared, field));  \
    OFFSET(Shared, field.payload, offsetof(Shared, field) + 8);            \
    FIELD(name, offsetof(Shared, field))
    RECORD(limit, powerLimitGpu, info.requestedmW);
    RECORD(average, avgPowerUsage, info.averageGpuPower);
    RECORD(instant, instPowerUsage, info.instGpuPower);
#ifdef NV00DE_RUSD_POLL_FAN
    CHECK(NV00DE_RUSD_POLL_FAN == 64 && RUSD_FAN_COOLER_MAX_COOLERS == 16);
    RECORD(fans, fanCoolerStatus, info.rpmCurr);
#endif
#ifndef NV2080_CTRL_CMD_CLK_PMUMON_CLK_DOMAINS_GET_SAMPLES
    CHECK(NV00DE_RUSD_POLL_CLOCK == 1 && RUSD_CLK_PUBLIC_DOMAIN_GRAPHICS == 0 &&
          RUSD_CLK_PUBLIC_DOMAIN_MEMORY == 1 && RUSD_CLK_PUBLIC_DOMAIN_VIDEO == 2);
    CHECK(sizeof(RUSD_CLK_PUBLIC_DOMAIN_INFO) == 4 || sizeof(RUSD_CLK_PUBLIC_DOMAIN_INFO) == 8);
    RECORD(clock, clkPublicDomainInfos, info[0].targetClkMHz);
    FIELD(clockStride, sizeof(RUSD_CLK_PUBLIC_DOMAIN_INFO) / 4);
#endif
#ifndef NV2080_CTRL_CMD_THERMAL_SYSTEM_EXECUTE_V2
    CHECK(NV00DE_RUSD_POLL_THERMAL == 16 && sizeof(NvTemp) == 4);
#ifdef TEMP_ARRAY
    RECORD(temp, temperatures[RUSD_TEMPERATURE_TYPE_GPU], temperature);
#else
    RECORD(temp, temperature, info.gpuTemperature);
#endif
#endif
#ifndef NV2080_CTRL_CMD_ECC_GET_VOLATILE_COUNTS
    CHECK(NV00DE_RUSD_POLL_MEMORY == 4);
    RECORD(ecc, memEcc, count[RUSD_MEMORY_ERROR_TYPE_TOTAL].correctedVolatile);
    OFFSET(Shared, memEcc.count[RUSD_MEMORY_ERROR_TYPE_TOTAL].uncorrectedVolatile,
           offsetof(Shared, memEcc) + 24);
#endif
    printf("},");
#endif
    return 0;
}
