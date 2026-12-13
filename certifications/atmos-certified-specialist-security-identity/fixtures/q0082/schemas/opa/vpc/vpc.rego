package atmos

import data.shared.tags

errors[msg] {
  key := tags.required[_]
  not input.vars.tags[key]
  msg := sprintf("tag %v is required", [key])
}
