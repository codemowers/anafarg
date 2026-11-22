import copy
import unittest

from server import Discovery, enrich_info_rows, info_join_plan


def row(**labels):
    return {"metric": {"job": "node-exporter", "instance": "node-1:9100", **labels},
            "values": [[100, "41"], [200, "42"]]}


class InfoJoinTests(unittest.TestCase):
    def test_same_instance_in_different_clusters_does_not_cross_join(self):
        base = [row(cluster="a", region="east"), row(cluster="b", region="east")]
        info = [row(cluster="a", region="east", model="disk-a"), row(cluster="b", region="east", model="disk-b")]
        plan = info_join_plan(base, info, "hardware_info")
        self.assertEqual(plan["keys"][:2], ["cluster", "region"])
        self.assertTrue(plan["eligible"])
        self.assertEqual([r["info"]["model"] for r in enrich_info_rows(base, info, plan)], ["disk-a", "disk-b"])

    def test_same_cluster_name_in_different_regions_is_separate(self):
        base = [row(cluster="production", region="east"), row(cluster="production", region="west")]
        info = [row(cluster="production", region="east", release="east-build"), row(cluster="production", region="west", release="west-build")]
        plan = info_join_plan(base, info, "build_info")
        self.assertEqual([r["info"]["release"] for r in enrich_info_rows(base, info, plan)], ["east-build", "west-build"])

    def test_missing_region_scope_is_not_inferred(self):
        plan = info_join_plan([row(cluster="a", region="east")], [row(cluster="a", model="test")], "hardware_info")
        self.assertFalse(plan["eligible"])
        self.assertIn("region", plan["reason"])

    def test_replica_copies_only_collapse_when_payloads_agree(self):
        base = [row(cluster="a", region="east")]
        info = [row(cluster="a", region="east", replica="p1", model="same"), row(cluster="a", region="east", replica="p2", model="same")]
        self.assertTrue(info_join_plan(base, info, "hardware_info")["eligible"])
        info[1]["metric"]["model"] = "different"
        self.assertFalse(info_join_plan(base, info, "hardware_info")["eligible"])

    def test_info_queries_and_caches_preserve_selected_scope(self):
        discovery = Discovery("http://unused")
        queries = []
        def prom(path, params):
            queries.append(params["query"])
            return {"data": {"result": []}}
        discovery.prom = prom
        discovery.info_rows("exporter", "device_info", {"cluster": "a", "region": "east"})
        discovery.info_rows("exporter", "device_info", {"cluster": "b", "region": "east"})
        self.assertEqual(len(queries), 2)
        self.assertIn('cluster="a"', queries[0])
        self.assertIn('region="east"', queries[0])
        self.assertIn('cluster="b"', queries[1])

    def test_partial_query_response_cannot_certify_uniqueness(self):
        discovery = Discovery("http://unused")
        discovery.prom = lambda *args: {"data": {"result": [row(model="test")]}, "warnings": ["store unavailable"]}
        rows, limited, warnings = discovery.info_rows("exporter", "hardware_info")
        self.assertTrue(limited)
        self.assertFalse(info_join_plan([row()], rows, "hardware_info", limited)["eligible"])

    def test_many_measurements_to_one_info_entity(self):
        base = [row(node="node-1", cpu="0"), row(node="node-1", cpu="1")]
        plan = info_join_plan(base, [row(node="node-1", release="6.8", machine="aarch64")], "node_uname_info")
        self.assertTrue(plan["eligible"])
        self.assertEqual((plan["matched"], plan["entities"]), (1, 1))
        self.assertEqual(plan["addedLabels"], ["machine", "release"])

    def test_disk_identity_prevents_cross_disk_matches(self):
        base = [row(device="/dev/sda", disk="0", name="temperature_celsius")]
        info = [row(device="/dev/sda", disk="0", serial="disk-a"), row(device="/dev/sdb", disk="0", serial="disk-b")]
        plan = info_join_plan(base, info, "smartmon_device_info")
        self.assertTrue(plan["eligible"])
        result = enrich_info_rows(base, info, plan)
        self.assertEqual(result[0]["info"], {"serial": "disk-a"})

    def test_identical_metadata_duplicates_are_harmless(self):
        base, info = [row(node="node-1")], [row(node="node-1", model="test")]
        plan = info_join_plan(base, info * 2, "hardware_info")
        self.assertTrue(plan["eligible"])

    def test_conflicting_payloads_disable_enrichment(self):
        base = [row(device="/dev/sda")]
        info = [row(device="/dev/sda", serial="a"), row(device="/dev/sda", serial="b")]
        plan = info_join_plan(base, info, "disk_info")
        self.assertFalse(plan["eligible"])
        self.assertEqual(plan["ambiguous"], 1)
        enriched = enrich_info_rows(base, info, plan)
        self.assertEqual(enriched[0]["infoStatus"], "ambiguous")
        self.assertEqual(enriched[0]["info"], {})

    def test_left_enrichment_preserves_unmatched_series_and_samples(self):
        base = [row(device="/dev/sda"), row(device="/dev/sdb")]
        original = copy.deepcopy(base)
        info = [row(device="/dev/sda", model="test")]
        plan = info_join_plan(base, info, "disk_info")
        result = enrich_info_rows(base, info, plan)
        self.assertTrue(plan["eligible"])
        self.assertEqual((plan["matched"], plan["unmatched"]), (1, 1))
        self.assertEqual(len(result), len(base))
        for before, after in zip(base, result):
            self.assertEqual(before["metric"], after["metric"])
            self.assertEqual(before["values"], after["values"])
        self.assertEqual(result[1]["infoStatus"], "unmatched")
        self.assertEqual(base, original)

    def test_finer_entity_is_not_joined_to_a_node(self):
        plan = info_join_plan([row(node="node-1")], [row(node="node-1", device="/dev/sda", model="test")], "disk_info")
        self.assertFalse(plan["eligible"])
        self.assertIn("finer", plan["reason"])

    def test_missing_keys_do_not_match_missing_keys(self):
        base = [row(node="node-1"), row(node="node-2")]
        info = [row(node="node-1", model="test")]
        del base[1]["metric"]["instance"]
        plan = info_join_plan(base, info, "hardware_info")
        self.assertEqual((plan["matched"], plan["unmatched"]), (1, 1))

    def test_capped_results_cannot_certify_uniqueness(self):
        plan = info_join_plan([row(node="node-1")], [row(node="node-1", model="test")], "hardware_info", limited=True)
        self.assertFalse(plan["eligible"])
        self.assertIn("capped", plan["reason"])

    def test_existing_labels_are_not_overwritten(self):
        plan = info_join_plan([row(model="original")], [row(model="different")], "hardware_info")
        self.assertFalse(plan["eligible"])
        self.assertEqual(plan["addedLabels"], [])

    def test_cluster_and_job_scope_are_required(self):
        self.assertFalse(info_join_plan([row()], [row(job="other", model="test")], "hardware_info")["eligible"])
        plan = info_join_plan([row()], [row(cluster="elsewhere", model="test")], "hardware_info")
        self.assertFalse(plan["eligible"])
        self.assertIn("Cluster", plan["reason"])


if __name__ == "__main__":
    unittest.main()
