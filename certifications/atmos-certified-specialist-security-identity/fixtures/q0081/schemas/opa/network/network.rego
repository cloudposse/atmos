package atmos

import data.common.limits

errors[msg] {
  not nat_count_allowed
  msg := sprintf("nat_count %v is not allowed", [input.vars.nat_count])
}

nat_count_allowed {
  limits.allowed_nat_counts[_] == input.vars.nat_count
}
