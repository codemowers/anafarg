// Browser unit formatting must match internal/units:
//   node ui/test_units.mjs
import assert from "node:assert/strict";
import { formatValue as fmt, duration, ageDuration, sortLabelValues } from "./embed.js";

const cases = [
 [100000,"pascals",false,"100k Pa"],[5,"meters_per_second",false,"5 m/s"],[9.81,"meters_per_second_squared",false,"9.81 m/s²"],
  [1024, "bytes", false, "1 KiB"], [1048576, "bytes", false, "1 MiB"], [-1073741824, "bytes", false, "-1 GiB"],
  [1536, "bytes", true, "1.5 KiB/s"], [0, "bytes", false, "0 B"], [0.125, "bytes", false, "0.125 B"],
  [0.000001, "seconds", false, "1µs"], [0.025, "seconds", false, "25ms"], [90, "seconds", false, "1m 30s"],
  [7200, "seconds", false, "2h"], [86400, "seconds", false, "1d"], [250, "milliseconds", false, "250ms"],
  [0.375, "ratio", false, "37.5 %"], [50, "percent", false, "50 %"], [1200000, "", false, "1.2M"],
  [1200000, "requests", true, "1.2M requests/s"], [NaN, "seconds", false, "—"], [Infinity, "bytes", false, "∞"],
  [-Infinity, "seconds", false, "−∞"], [Infinity, "ratio", true, "∞"], [1050, "days", false, "2y 320d"], [1050 * 24, "hours", false, "2y 320d"],
  [2 * 3600 + 15 * 60 + 40, "seconds", false, "2h 16m"], [3 * 86400 + 4 * 3600, "seconds", false, "3d 4h"],
  [59.9996, "seconds", false, "1m"], [3599.9, "seconds", false, "1h"], [365 * 86400 - 1, "seconds", false, "1y"],
  [-90, "seconds", false, "-1m 30s"], [1.25, "seconds", false, "1.3s"], [1.25, "milliseconds", false, "1.3ms"],
  [0, "seconds", false, "0s"], [0.4, "nanoseconds", false, "0.4ns"], [90, "seconds", true, "(1m 30s)/s"],
  [1000, "", true, "1k/s"], [0.389, "", true, "0.389/s"], [2048, "bits", false, "2 Kibit"], [42, "celsius", false, "42 °C"],
  [0.005, "volts", false, "0.005 V"], [0.142, "cores", false, "142m"], [27.3, "cores", false, "27.3 cores"],
  [1234, "", false, "1.23k"], [999.5, "", false, "1000"],
];
for (const [v, unit, rate, want] of cases) assert.equal(fmt(v, unit, rate), want, `${v} ${unit} ${rate}`);
const now = 1700000000;
assert.equal(fmt(now - 180, "seconds", false, true, now), "3m ago");
assert.equal(fmt(now + 7200, "seconds", false, true, now), "in 2h");
assert.equal(fmt(now - 1050 * 86400, "seconds", false, true, now), "2y 320d ago");
assert.equal(fmt(now, "seconds", false, true, now), "just now");
assert.equal(duration(0), "0s");
assert.equal(ageDuration(55.378), "55s");
assert.equal(ageDuration(1.25), "1.3s");
assert.equal(fmt(now - 55.378, "seconds", false, true, now), "55s ago");
console.log(`${cases.length + 8} unit checks passed`);
assert.deepEqual(sortLabelValues(["10", "2", "1"]), ["1", "2", "10"]);
assert.deepEqual(sortLabelValues(["1e2", "-2", ".5", "0", "1.25"]), ["-2", "0", ".5", "1.25", "1e2"]);
assert.deepEqual(sortLabelValues(["10", "item", "2"]), ["10", "item", "2"]);
assert.deepEqual(sortLabelValues(["NaN", "2", "1"]), ["NaN", "2", "1"]);

const {parseDuration}=await import("./embed.js");
assert.equal(parseDuration("500ms"),.5);assert.equal(parseDuration("1.5s"),1.5);
