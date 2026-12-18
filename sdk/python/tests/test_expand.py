"""replace_column emits the same bytes as the Go and TypeScript SDKs, phase by phase.

Each phase emits what the TS SDK's emits, each unsafe step warns and no safe one does, a replacement
nothing can carry out is refused by every phase, and a replacement is a value so deriving one leaves
the original alone.
"""

from __future__ import annotations

import unittest

from migr.expand import ReplacementError, replace_column
from migr.migration import Migration
from migr.type import t

from .support import RecordingSchema


def _run(phase: Migration, direction: str):
    schema = RecordingSchema(mode="plan", direction=direction)
    if direction == "up":
        phase.up(schema)
    else:
        assert phase.down is not None, "the phase authors no down"
        phase.down(schema)
    from migr.operation import encode

    return [encode(op) for op in schema.emitted], schema.warnings


def _email():
    return replace_column("users", "email", t.string(255)).with_(t.string(320))


class ExpandTest(unittest.TestCase):
    def test_keep_name_form_emits_four_phases_both_directions(self) -> None:
        r = _email()
        cases = [
            (
                r.expand(),
                "up",
                [
                    '{"op":"add_column","table":"users","column":'
                    '{"name":"email_next","type":"string(320)","nullable":true}}'
                ],
            ),
            (
                r.expand(),
                "down",
                [
                    '{"op":"drop_column","table":"users","column":"email_next","from":'
                    '{"name":"email_next","type":"string(320)","nullable":true}}'
                ],
            ),
            (
                r.backfill(),
                "up",
                [
                    '{"op":"data_transform","table":"users","column":"email_next",'
                    '"type":"string(320)","from":"email","function":"copy"}'
                ],
            ),
            (r.backfill(), "down", []),
            (
                r.swap(),
                "up",
                [
                    '{"op":"alter_column","table":"users","column":"email","nullable":true,'
                    '"from":{"nullable":false}}',
                    '{"op":"alter_column","table":"users","column":"email_next","nullable":false,'
                    '"from":{"nullable":true}}',
                    '{"op":"rename_column","table":"users","from":"email","to":"email_old"}',
                    '{"op":"rename_column","table":"users","from":"email_next","to":"email"}',
                ],
            ),
            (
                r.swap(),
                "down",
                [
                    '{"op":"rename_column","table":"users","from":"email","to":"email_next"}',
                    '{"op":"rename_column","table":"users","from":"email_old","to":"email"}',
                    '{"op":"alter_column","table":"users","column":"email_next","nullable":true,'
                    '"from":{"nullable":false}}',
                    '{"op":"alter_column","table":"users","column":"email","nullable":false,'
                    '"from":{"nullable":true}}',
                ],
            ),
            (
                r.contract(),
                "up",
                [
                    '{"op":"drop_column","table":"users","column":"email_old","from":'
                    '{"name":"email_old","type":"string(255)","nullable":true}}'
                ],
            ),
            (
                r.contract(),
                "down",
                [
                    '{"op":"add_column","table":"users","column":'
                    '{"name":"email_old","type":"string(255)","nullable":true}}',
                    '{"op":"data_transform","table":"users","column":"email_old",'
                    '"type":"string(255)","from":"email","function":"copy"}',
                ],
            ),
        ]
        for phase, direction, want in cases:
            with self.subTest(direction=direction, phase=phase.phase.name):
                documents, _ = _run(phase, direction)
                self.assertEqual(documents, want)

    def test_rename_form_swaps_no_names_and_contract_drops_original(self) -> None:
        r = replace_column("users", "email", t.string(255)).rename_to("email_address")

        up, _ = _run(r.expand(), "up")
        self.assertIn('"name":"email_address"', "".join(up))

        swap, _ = _run(r.swap(), "up")
        self.assertEqual(len(swap), 2)
        self.assertNotIn("rename_column", "".join(swap))

        contract_up, _ = _run(r.contract(), "up")
        self.assertIn('"column":"email","from"', "".join(contract_up))

        contract_down, _ = _run(r.contract(), "down")
        self.assertIn(
            '"column":"email","type":"string(255)","from":"email_address"',
            "".join(contract_down),
        )

    def test_lossy_contract_is_irreversible_and_says_why(self) -> None:
        lossy = _email().through("lower").contract()
        self.assertIsNone(lossy.down)
        self.assertIn("through lower", lossy.irreversible)
        self.assertIsNotNone(_email().contract().down)

    def test_only_unsafe_steps_warn(self) -> None:
        r = _email()
        cases = [
            (r.expand(), "up", None),
            (r.expand(), "down", 'unsafe step: expand down: drops "users"."email_next"'),
            (r.backfill(), "up", None),
            (r.backfill(), "down", None),
            (r.swap(), "up", 'unsafe step: swap: "users"."email" now names the new column'),
            (
                r.swap(),
                "down",
                'unsafe step: swap down: "users"."email" is the column an app reads again',
            ),
            (
                r.contract(),
                "up",
                'unsafe step: contract: drops "users"."email_old" and the values in it',
            ),
            (r.contract(), "down", None),
        ]
        for phase, direction, want in cases:
            with self.subTest(direction=direction, phase=phase.phase.name):
                _, warnings = _run(phase, direction)
                if want is None:
                    self.assertEqual(warnings, [])
                else:
                    self.assertEqual(len(warnings), 1)
                    self.assertTrue(warnings[0].startswith(want), warnings[0])

    def test_each_phase_waits_on_the_one_before_it(self) -> None:
        r = replace_column("users", "email", t.string(255)).with_(t.string(320))

        def document(phase):
            p = phase.phase
            out = {"change": p.change, "name": p.name}
            if p.after is not None:
                out["after"] = p.after
            return out

        self.assertEqual(document(r.expand()), {"change": "users.email", "name": "expand"})
        self.assertEqual(
            document(r.backfill()),
            {"change": "users.email", "name": "backfill", "after": "expand"},
        )
        self.assertEqual(
            document(r.swap()), {"change": "users.email", "name": "swap", "after": "backfill"}
        )
        self.assertEqual(
            document(r.contract()),
            {"change": "users.email", "name": "contract", "after": "swap"},
        )
        self.assertEqual(
            document(r.through("lower").contract()),
            {"change": "users.email", "name": "contract", "after": "swap"},
        )

    def test_a_replacement_that_cannot_be_carried_out_is_refused_by_every_phase(self) -> None:
        refused = [
            (replace_column("", "email", t.string(255)).with_(t.text()), "table is required"),
            (replace_column("users", "", t.string(255)).with_(t.text()), "column is required"),
            (replace_column("users", "email", t.string(255)), "nothing to replace"),
            (
                replace_column("users", "email", t.string(255)).with_(t.string(255)),
                "nothing to replace",
            ),
            (_email().via("email"), "is the column being replaced"),
            (_email().retire("email"), "is the column being replaced"),
            (_email().via("spare").retire("spare"), "cannot name both"),
            (
                replace_column("users", "email", t.string(255)).rename_to("email"),
                "names the column it renames",
            ),
            (_email().rename_to("address").via("spare"), "via and retire name nothing"),
            (_email().through("reverse"), "unknown function"),
        ]
        for r, why in refused:
            with self.subTest(why=why):
                with self.assertRaises(ReplacementError) as caught:
                    r.validate()
                self.assertIn(why, str(caught.exception))

                for phase in (r.expand(), r.backfill(), r.swap(), r.contract()):
                    with self.assertRaises(ReplacementError):
                        _run(phase, "up")
                    with self.assertRaises(ReplacementError):
                        phase.validate()

    def test_a_replacement_is_a_value(self) -> None:
        base = _email()
        base.rename_to("email_address").through("lower").null()

        up, _ = _run(base.expand(), "up")
        self.assertIn('"name":"email_next"', "".join(up))

    def test_a_nullable_column_is_not_relaxed_and_a_nullable_result_is_not_tightened(self) -> None:
        r = replace_column("users", "email", t.string(255)).was_null().with_(t.string(320)).null()
        swap, _ = _run(r.swap(), "up")
        self.assertEqual(len(swap), 2)
        self.assertNotIn("alter_column", "".join(swap))


if __name__ == "__main__":
    unittest.main()
