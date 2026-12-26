import unittest

from freelancer_business_team import (
    ROLE_IDS,
    BootstrapError,
    bootstrap,
    role_definitions,
    team_definition,
    team_spec,
    validate_roles,
)


class FakeStudio:
    def __init__(self):
        self.calls = []
        self.agents = {}
        self.teams = {}

    def call(self, method, params):
        self.calls.append(method)
        if method == "tool.list":
            return {"tools": [{"name": name} for name in {
                "file_read", "file_write", "file_list", "file_glob", "file_grep",
                "artifact_create", "artifact_get_source", "terminal",
            }]}
        if method == "agent.list":
            return {"agents": list(self.agents.values())}
        if method == "agent.create":
            agent = dict(params)
            self.agents[agent["id"]] = agent
            return {"agent_id": agent["id"], "manifest": agent}
        if method == "agent.get":
            return {"agent": self.agents[params["agent_id"]]}
        if method == "teams.list":
            return {"teams": [{"name": name} for name in self.teams]}
        if method == "teams.register":
            definition = params["definition"]
            self.teams[definition["name"]] = definition
            return {"status": "ok", "team": definition["name"]}
        if method == "teams.status":
            definition = self.teams[params["team"]]
            return {
                "status": "ok",
                "team": definition["name"],
                "lifecycle": "ACTIVE",
                "members": definition["members"],
                "tasks": {},
            }
        raise AssertionError("unexpected RPC: %s" % method)


class RoleDefinitionTests(unittest.TestCase):
    def test_six_roles_have_complete_versioned_contracts(self):
        roles = role_definitions()
        self.assertEqual(tuple(roles), ROLE_IDS)
        for role_id, role in roles.items():
            for section in (
                "Inputs:", "Deliverable:", "Completion criteria:", "Handoff:",
                "Rejection and rework:", "Version linkage:",
            ):
                self.assertIn(section, role["system_prompt"], role_id)
            self.assertEqual(role["id"], "freelancer-" + role_id)
            self.assertIn("freelancer-local", role["tags"])
            self.assertIn("Never bid", role["system_prompt"])
            self.assertIn("human approval", role["system_prompt"])

    def test_scout_is_bounded_to_existing_read_only_collector(self):
        prompt = role_definitions()["scout"]["system_prompt"]
        self.assertIn("scripts/freelancer_scout.py", prompt)
        self.assertIn("BODY.PEEK[]", prompt)
        self.assertIn("Never use unrestricted HTTP tools", prompt)
        self.assertNotIn("http_request", role_definitions()["scout"]["tools"])

    def test_role_tool_validation_fails_visibly(self):
        with self.assertRaisesRegex(BootstrapError, "missing tools"):
            validate_roles(role_definitions(), {"file_read"})

    def test_team_uses_same_role_contracts_without_execution(self):
        roles = role_definitions()
        team = team_definition(roles)
        self.assertEqual(team["name"], "freelancer-business")
        self.assertEqual([m["name"] for m in team["members"]], list(ROLE_IDS))
        for member in team["members"]:
            self.assertEqual(member["context"], roles[member["name"]]["system_prompt"])
            self.assertEqual(member["tool_allowlist"], roles[member["name"]]["tools"])
            self.assertEqual(member["permission_mode"], "approved")
            self.assertGreater(member["budget_tokens"], 0)
            self.assertLessEqual(member["budget_tokens"], team["lead_budget_tokens"])
        self.assertIn("Human approval gates", team_spec(roles))


class BootstrapTests(unittest.TestCase):
    def test_creates_and_verifies_all_roles_before_team(self):
        studio = FakeStudio()
        result = bootstrap(studio)
        self.assertEqual(result["created"], list(ROLE_IDS))
        self.assertEqual(result["team"], "freelancer-business")
        first_team_call = studio.calls.index("teams.register")
        self.assertEqual(studio.calls.count("agent.create"), 6)
        self.assertEqual(studio.calls.count("agent.get"), 6)
        self.assertTrue(all(
            call in {"tool.list", "agent.list", "agent.create", "agent.get"}
            for call in studio.calls[:first_team_call] if call != "teams.list"
        ))
        self.assertNotIn("teams.add_task", studio.calls)
        self.assertNotIn("teams.run_member", studio.calls)
        self.assertNotIn("teams.lead_start", studio.calls)
        # Documented agent lifecycle only (agent-studio AgentDefinition.validate):
        # draft | published | archived. "active" is not a create-time state and
        # is rejected by agent-studio #960.
        registered = [a["status"] for a in studio.agents.values()]
        self.assertEqual(registered, ["published"] * 6)

    def test_repeat_does_not_duplicate_roles_or_team(self):
        studio = FakeStudio()
        bootstrap(studio)
        studio.calls.clear()
        result = bootstrap(studio)
        self.assertEqual(result["created"], [])
        self.assertEqual(result["reused"], list(ROLE_IDS))
        self.assertNotIn("agent.create", studio.calls)
        self.assertNotIn("teams.register", studio.calls)

    def test_guard_runs_immediately_before_each_mutation(self):
        studio = FakeStudio()
        observations = []

        def guard():
            observations.append((len(studio.agents), len(studio.teams)))

        bootstrap(studio, mutation_guard=guard)
        self.assertEqual(observations, [
            (0, 0), (1, 0), (2, 0), (3, 0), (4, 0), (5, 0), (6, 0),
        ])

    def test_snapshot_change_denies_next_role_without_further_mutation(self):
        studio = FakeStudio()
        original = dict(role_definitions()["builder"])
        calls = 0

        def guard():
            nonlocal calls
            calls += 1
            if calls == 2:
                raise BootstrapError("ownership_snapshot_changed")

        with self.assertRaisesRegex(BootstrapError, "ownership_snapshot_changed"):
            bootstrap(studio, mutation_guard=guard)
        self.assertEqual(len(studio.agents), 1)
        self.assertNotIn(original["id"], studio.agents)
        self.assertEqual(studio.teams, {})

    def test_entry_denial_prevents_every_mutation(self):
        studio = FakeStudio()

        def guard():
            raise BootstrapError("ownership_missing")

        with self.assertRaisesRegex(BootstrapError, "ownership_missing"):
            bootstrap(studio, mutation_guard=guard)
        self.assertEqual(studio.agents, {})
        self.assertEqual(studio.teams, {})
        self.assertNotIn("agent.create", studio.calls)
        self.assertNotIn("teams.register", studio.calls)

    def test_guard_denies_team_registration(self):
        studio = FakeStudio()
        studio.agents = {role["id"]: dict(role) for role in role_definitions().values()}

        def guard():
            raise BootstrapError("ownership_revoked")

        with self.assertRaisesRegex(BootstrapError, "ownership_revoked"):
            bootstrap(studio, mutation_guard=guard)
        self.assertEqual(studio.teams, {})
        self.assertNotIn("teams.register", studio.calls)


if __name__ == "__main__":
        studio = FakeStudio()
        conflict = dict(role_definitions()["scout"])
        conflict["system_prompt"] = "different"
        studio.agents[conflict["id"]] = conflict
        with self.assertRaisesRegex(BootstrapError, "role conflict"):
            bootstrap(studio)
        self.assertNotIn("agent.create", studio.calls)
        self.assertNotIn("teams.register", studio.calls)


if __name__ == "__main__":
    unittest.main()
