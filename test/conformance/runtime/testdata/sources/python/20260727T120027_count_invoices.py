from migr import SequenceDef

created = SequenceDef(start=1000, increment=-5, min=-100, max=1000000, cache=20, cycle=True)
restated = SequenceDef(start=1000, increment=-10, min=-100, max=1000000, cache=50, cycle=True)


def up(s):
    s.sequence("invoice_numbers").create(created).alter(restated).was(created).apply()


def down(s):
    s.sequence("invoice_numbers").alter(created).was(restated).drop().was(created).apply()
