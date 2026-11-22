import unittest

from server import Discovery, family, infer, selector, smart_attribute_metric, target_details


class DiscoveryTests(unittest.TestCase):
    def test_nvme_reported_thousands_of_sectors_are_normalized_to_bytes(self):
        for name in ("nvme_data_units_written_total", "nvme_data_units_read_total"):
            metric = infer(name, set(), {name: [{"type": "counter"}]})
            self.assertEqual(metric["unit"], "bytes")
            self.assertEqual(metric["normalization"]["factor"], 512 * 1000)
            self.assertEqual(metric["type"], "rate")
            discovery = Discovery("http://unused")
            queries = []
            def prom(path, params):
                queries.append(params["query"])
                return {"data": {"result": []}}
            discovery.prom = prom
            discovery.chart({"id": "nvme", "job": "node-exporter", "metrics": [metric]}, name, {}, 900)
            self.assertIn("rate(", queries[0])
            self.assertTrue(queries[0].endswith("* 512000"))

    def test_documented_numeric_state_mapping(self):
        metric = infer("container_health_state", set(), {"container_health_state": [{"type": "gauge"}]})
        self.assertEqual(metric["type"], "state")
        self.assertEqual(metric["state"]["values"]["-1"]["name"], "No health check")
        self.assertEqual(metric["state"]["values"]["0"]["name"], "Starting / unhealthy")
        discovery = Discovery("http://unused")
        samples = [[1, "-1"], [2, "0"], [3, "1"], [4, "2"]]
        discovery.prom = lambda *args: {"data": {"result": [{"metric": {"pod": "api"}, "values": samples}]}}
        chart = discovery.chart({"id": "container", "job": "kubelet", "metrics": [metric]}, metric["name"], {}, 900)
        self.assertEqual(chart["type"], "state")
        self.assertEqual(chart["stateEncoding"], "numeric")
        self.assertEqual(chart["series"][0]["values"], samples)
        self.assertTrue(any("Unknown" in warning for warning in chart["warnings"]))
        self.assertNotIn("stateLabel", chart)

    def test_smart_attributes_have_separate_units_without_automatic_rates(self):
        base = {"name": "smartmon_attr_raw_value", "members": ["smartmon_attr_raw_value"], "type": "line"}
        temperature = smart_attribute_metric(base, "temperature_celsius", 4)
        hours = smart_attribute_metric(base, "power_on_hours", 4)
        pending = smart_attribute_metric(base, "current_pending_sector", 4)
        self.assertEqual((temperature["unit"], hours["unit"], pending["unit"]), ("celsius", "hours", "sectors"))
        self.assertEqual(hours["type"], "line")
        self.assertEqual(temperature["fixedLabels"], {"name": "temperature_celsius"})
        self.assertNotEqual(temperature["name"], hours["name"])
        for name in ("raw_read_error_rate", "seek_error_rate", "spin_up_time", "unknown_vendor_field"):
            self.assertEqual(smart_attribute_metric(base, name, 4)["type"], "unsupported")

    def test_smart_attribute_query_filters_before_series_limit(self):
        metric = smart_attribute_metric({"members": ["smartmon_attr_raw_value"]}, "power_on_hours", 4)
        discovery = Discovery("http://unused")
        queries = []
        def prom(path, params):
            queries.append(params["query"])
            return {"data": {"result": []}}
        discovery.prom = prom
        result = discovery.chart({"id": "smart", "job": "exporter", "metrics": [metric]}, metric["name"], {}, 900)
        self.assertIn('__name__="smartmon_attr_raw_value"', queries[0])
        self.assertIn('name="power_on_hours"', queries[0])
        self.assertNotIn("rate(", queries[0])
        self.assertEqual(result["metric"]["unit"], "hours")

    def test_counter_metadata_and_suffix(self):
        self.assertEqual(infer("requests_total", set(), {})["type"], "rate")
        self.assertEqual(infer("unusual_name", set(), {"unusual_name": [{"type": "counter"}]})["type"], "rate")

    def test_unknowns_and_conflicting_metadata_are_explicit(self):
        self.assertEqual(infer("mystery", set(), {})["type"], "unsupported")
        metric = infer("runtime_bytes", set(), {"runtime_bytes": [{"type": "counter"}, {"type": "gauge"}]})
        self.assertEqual(metric["type"], "unsupported")
        self.assertIn("Conflicting", metric["reason"])

    def test_histogram_family_components_collapse(self):
        names = {"latency_bucket", "latency_sum", "latency_count"}
        for name in names:
            self.assertEqual(family(name, names, {}), "latency")
        metric = infer("latency", names, {})
        self.assertEqual((metric["type"], metric["encoding"]), ("heatmap", "classic"))

    def test_summary_components_inherit_parent_metadata(self):
        base = "apiserver_admission_step_admission_duration_seconds_summary"
        metadata = {base: [{"type": "summary", "help": "Admission latency"}]}
        for suffix, unit in (("_sum", "seconds"), ("_count", "observations")):
            metric = infer(base + suffix, {base + "_sum", base + "_count"}, metadata)
            self.assertEqual((metric["type"], metric["unit"]), ("rate", unit))
            self.assertIn("Admission latency", metric["help"])
            discovery = Discovery("http://unused")
            queries = []
            def prom(path, params):
                queries.append(params["query"])
                return {"data": {"result": []}}
            discovery.prom = prom
            discovery.chart({"id": "summary", "job": "kubelet", "metrics": [metric]}, metric["name"], {}, 900)
            self.assertIn("rate(", queries[0])
            self.assertIn(base + suffix, queries[0])
        signed = infer("temperature_sum", set(), {"temperature": [{"type": "summary"}]})
        self.assertEqual(signed["type"], "line", "Do not rate sums of potentially signed observations")
        self.assertEqual(infer("orphan_sum", set(), {})["type"], "unsupported")

    def test_created_components_are_timestamps_only_with_parent_evidence(self):
        metric = infer("requests_created", set(), {"requests": [{"type": "counter"}]})
        self.assertEqual((metric["type"], metric["unit"], metric["timestamp"]), ("line", "seconds", True))
        self.assertEqual(infer("mystery_created", set(), {})["type"], "unsupported")

    def test_information_and_state_conventions(self):
        self.assertEqual(infer("node_uname_info", set(), {})["type"], "info")
        self.assertEqual(infer("kube_pod_status_phase", set(), {})["type"], "state")

    def test_selector_escapes_values_and_only_known_labels(self):
        query = selector('metric', 'a"b', {"namespace": 'demo"} or up', "not_a_label": "evil"})
        self.assertIn('job="a\\"b"', query)
        self.assertIn('namespace="demo\\"} or up"', query)
        self.assertNotIn("not_a_label", query)

    def test_node_exporter_pod_is_a_node_source(self):
        target = {"labels": {"job": "monitoring/node-exporter", "pod": "exporter-pod", "node": "node-1"},
                  "scrapeUrl": "https://[fd00::1]:9100/metrics"}
        result = target_details(target)
        self.assertEqual((result["kind"], result["host"], result["port"], result["path"]),
                         ("Node", "fd00::1", 9100, "/metrics"))
        self.assertEqual(result["pod"], "exporter-pod")

    def test_exporter_image_is_taken_from_target_discovery_not_workload_labels(self):
        source = target_details({"labels": {"job": "kubelet", "image": "application:v1"},
                                 "scrapeUrl": "http://node:10250/metrics/cadvisor"})
        self.assertEqual(source["image"], "")
        source = target_details({"labels": {"job": "node-exporter"}, "scrapeUrl": "http://node:9100/metrics",
                                 "discoveredLabels": {"__meta_kubernetes_pod_container_image": "prom/node-exporter:v1.10.2"}})
        self.assertEqual(source["image"], "prom/node-exporter:v1.10.2")

    def test_pod_identity_comes_from_discovery(self):
        result = target_details({"labels": {"job": "app"}, "scrapeUrl": "http://10.1.2.3:8080/stats",
                                 "discoveredLabels": {"__meta_kubernetes_pod_name": "app-123", "__meta_kubernetes_pod_node_name": "node-2"}})
        self.assertEqual((result["kind"], result["pod"], result["node"]), ("Pod", "app-123", "node-2"))

    def test_classic_buckets_are_not_painted_cumulatively(self):
        result = {"buckets": []}
        Discovery.classic_heatmap([
            {"metric": {"le": "1"}, "values": [[1, "3"], [2, "4"]]},
            {"metric": {"le": "+Inf"}, "values": [[1, "8"], [2, "10"]]},
        ], result)
        self.assertEqual(result["buckets"][1]["values"], [[1, 5], [2, 6]])
        self.assertIn("+Inf", result["buckets"][1]["label"])

    def test_incompatible_classic_bucket_values_are_reported(self):
        with self.assertRaisesRegex(ValueError, "Nonmonotonic"):
            Discovery.classic_heatmap([
                {"metric": {"le": "1"}, "values": [[1, "5"]]},
                {"metric": {"le": "2"}, "values": [[1, "3"]]},
            ], {"buckets": []})

    def test_native_histogram_decoding(self):
        result = {"buckets": []}
        Discovery.native_heatmap([{"histograms": [[1, {"buckets": [[0, "0.5", "1", "7"]]}]]}], result)
        self.assertEqual(result["buckets"], [{"label": "0.5 … 1", "values": [[1, 7]]}])

    def test_source_paths_are_matched_to_actual_provider_metrics(self):
        discovery = Discovery("http://unused")
        discovery.prom = lambda *args: {"data": {"result": [{"metric": {"instance": "node:10250", "metrics_path": "/metrics/cadvisor"}}]}}
        provider = {"id": "container", "job": "kubelet", "metrics": [{"members": ["container_cpu_total"]}],
                    "sources": [{"instance": "node:10250", "path": p, "kind": "Node"} for p in ["/metrics", "/metrics/cadvisor"]]}
        sources = discovery.provider_details(provider)["sources"]
        self.assertEqual([s["path"] for s in sources], ["/metrics/cadvisor"])


if __name__ == "__main__":
    unittest.main()
