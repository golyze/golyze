# zxcvbn-go (copy)

A copy of github.com/ccojocar/zxcvbn-go v1.0.4 (MIT, see LICENSE.txt),
used by gosec's G101. The frequency lists and matchers load on first use
instead of in `init`: decoding them took 12ms at the start of every golt
run, including runs that never reach gosec. Tests and the test app are
left out.
