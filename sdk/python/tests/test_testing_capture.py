"""A capture is a statement about a real run, made against a recording host in this process."""

import unittest

from migr import t as types
from migr.migration import Migration
from migr.schema import Info, Verdict
from migr.testing import answer, capture, capture_down, documents, reversal
from migr.testing.capture import Stage
from migr.testing.host import UnstagedError

THE_TABLE = "users"
THE_READ = "SELECT count(*) FROM users"
THE_STATEMENT = "UPDATE users SET tier = 1"


def _creates_up(s):
    s.create_table(THE_TABLE).column("id", types.int64()).column(
        "email", types.string(255)
    ).primary_key("id").apply()


def _creates_down(s):
    from migr import Column, TableDef

    s.table(THE_TABLE).drop().was(
        TableDef(
            columns=[
                Column(name="id", type=types.int64()),
                Column(name="email", type=types.string(255)),
            ],
            primary_key=["id"],
        )
    ).apply()


CREATES = Migration(up=_creates_up, down=_creates_down)
DERIVES = Migration(up=lambda s: s.table(THE_TABLE).add_column("tier", types.int32()).null().apply())
ONE_WAY = Migration(
    up=lambda s: s.table(THE_TABLE).drop_column("legacy").apply(),
    irreversible="the dropped values are not recoverable; restore from a backup",
)


def _branches_up(s):
    rows = s.query(THE_READ)
    change = s.table(THE_TABLE).add_column("tier", types.int32())
    (change.null() if rows.rows[0][0] != "0" else change).apply()


BRANCHES = Migration(up=_branches_up)


def _mixes_up(s):
    outcome = s.exec(THE_STATEMENT)
    s.log("info", "backfilled", {"rows": outcome.rows_affected, "executed": str(outcome.executed)})
    s.table(THE_TABLE).add_index("idx_users_tier", "tier").apply()


def _mixes_down(s):
    from migr import IndexDef

    s.table(THE_TABLE).drop_index("idx_users_tier").was(IndexDef(columns=["tier"])).apply()


MIXES = Migration(up=_mixes_up, down=_mixes_down)


def _derives_over_statement(s):
    s.exec(THE_STATEMENT)
    s.table(THE_TABLE).add_index("idx_users_tier", "tier").apply()


DERIVES_OVER_STATEMENT = Migration(up=_derives_over_statement)


def _asks_up(s):
    from migr.operation import AddIndex

    facts = s.info()
    op = AddIndex(table=THE_TABLE, name="idx_users_email", columns=["email"])
    verdict = s.capability(op)
    s.log("debug", "asked", {"driver": facts.driver, "support": verdict.support})
    s.apply(op)


ASKS = Migration(up=_asks_up)
FORGETFUL = Migration(up=lambda s: s.table(THE_TABLE).add_column("tier", types.int32()))


def _swallows_up(s):
    try:
        s.query(THE_READ)
    except Exception:
        pass
    s.table(THE_TABLE).add_column("tier", types.int32()).null().apply()


SWALLOWS = Migration(up=_swallows_up)

_INFO = Info(database="default", driver="postgres", server="17.2", transactional_ddl=True, mode="apply")


def counted(rows: str) -> dict:
    return {THE_READ: answer(["count"], [rows])}


class CaptureTest(unittest.TestCase):
    def test_holds_documents(self) -> None:
        from migr.operation import AddColumn, CreateTable
        from migr.column import Column

        captured = capture(CREATES)
        captured.is_(
            CreateTable(
                table=THE_TABLE,
                columns=[
                    Column(name="id", type=types.int64()),
                    Column(name="email", type=types.string(255)),
                ],
                primary_key=["id"],
            )
        )
        self.assertEqual(captured.kinds(), ["create_table"])

    def test_authored_down_captured(self) -> None:
        self.assertEqual(capture_down(CREATES).kinds(), ["drop_table"])

    def test_both_modes_emit_the_same(self) -> None:
        applying = capture(CREATES, Stage(mode="apply"))
        planning = capture(CREATES, Stage(mode="plan"))

        self.assertEqual(applying.operations, planning.operations)

    def test_statement_held_under_plan(self) -> None:
        held = capture(MIXES, Stage(mode="plan"))
        performed = capture(MIXES, Stage(mode="apply", affected={THE_STATEMENT: "41"}))

        self.assertEqual(held.statements[0].sql, THE_STATEMENT)
        self.assertEqual(performed.statements[0].sql, THE_STATEMENT)
        self.assertEqual(held.logs[0].fields["executed"], "False")
        self.assertEqual(held.logs[0].fields["rows"], "0")
        self.assertEqual(performed.logs[0].fields["executed"], "True")
        self.assertEqual(performed.logs[0].fields["rows"], "41")

    def test_mode_is_apply_by_default(self) -> None:
        self.assertEqual(capture(MIXES).logs[0].fields["executed"], "True")

    def test_staged_read_branches(self) -> None:
        empty = capture(BRANCHES, Stage(reads=counted("0")))
        loaded = capture(BRANCHES, Stage(reads=counted("12")))

        self.assertEqual(empty.operations[0]["column"]["nullable"], False)
        self.assertEqual(loaded.operations[0]["column"]["nullable"], True)
        self.assertEqual(loaded.reads[0].sql, THE_READ)

    def test_unstaged_read_refused(self) -> None:
        with self.assertRaises(UnstagedError) as caught:
            capture(BRANCHES)

        self.assertRegex(str(caught.exception), r"SELECT count\(\*\) FROM users")

    def test_swallowed_refusal_still_fails(self) -> None:
        with self.assertRaises(UnstagedError):
            capture(SWALLOWS)

    def test_info_and_capability_refused_until_staged(self) -> None:
        with self.assertRaisesRegex(UnstagedError, r"host\.info"):
            capture(ASKS)

        with self.assertRaisesRegex(UnstagedError, "add_index"):
            capture(ASKS, Stage(info=_INFO))

    def test_staged_engine_told_except_mode(self) -> None:
        captured = capture(
            ASKS,
            Stage(
                mode="plan",
                info=_INFO,
                verdicts={"add_index": Verdict(support="native", lock="lock_free")},
            ),
        )

        self.assertEqual(captured.logs[0].fields["driver"], "postgres")
        self.assertEqual(captured.logs[0].fields["support"], "native")

    def test_never_applied_fails(self) -> None:
        with self.assertRaisesRegex(Exception, "never applied"):
            capture(FORGETFUL)

    def test_reversal(self) -> None:
        authored = reversal(CREATES)
        self.assertEqual(authored.undo, "authored")
        self.assertEqual(len(authored.down.operations), 1)

        derived = reversal(DERIVES)
        self.assertEqual(derived.undo, "derived")
        self.assertEqual(len(derived.down.operations), 0)

        declared = reversal(ONE_WAY)
        self.assertEqual(declared.undo, "declared")
        self.assertEqual(declared.reason, ONE_WAY.irreversible)

    def test_no_down_cannot_be_captured(self) -> None:
        with self.assertRaisesRegex(Exception, "not recoverable"):
            capture_down(ONE_WAY)

        with self.assertRaisesRegex(Exception, "reversal"):
            capture_down(DERIVES)

    def test_derived_over_statement_reported(self) -> None:
        with self.assertRaises(AssertionError) as caught:
            reversal(DERIVES_OVER_STATEMENT)

        message = str(caught.exception)
        for phrase in ["authors no down", THE_STATEMENT, "no inverse to derive", "committed on its own"]:
            self.assertIn(phrase, message)

    def test_authored_down_over_statement_not_reported(self) -> None:
        reversed_ = reversal(MIXES)

        self.assertEqual(len(reversed_.up.statements), 1)
        self.assertEqual(len(reversed_.down.operations), 1)

    def test_is_compares_documents_not_shape(self) -> None:
        from migr.operation import AddColumn
        from migr.column import Column

        captured = capture(DERIVES)
        wrong = AddColumn(table=THE_TABLE, column=Column(name="tier", type=types.int64(), nullable=True))

        with self.assertRaises(AssertionError):
            captured.is_(wrong)

        self.assertEqual(captured.kinds(), [d["op"] for d in documents(wrong)])

    def test_answer_renders_text(self) -> None:
        rows = answer(["id", "email"], ["1", "a@example.com"], ["2", None])

        self.assertEqual(len(rows.rows), 2)
        self.assertIsNone(rows.rows[1][1])


if __name__ == "__main__":
    unittest.main()
