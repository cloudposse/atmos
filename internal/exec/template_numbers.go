package exec

import (
	"github.com/cloudposse/atmos/pkg/function/literalsource"
	"github.com/cloudposse/atmos/pkg/template/render"
)

func templateData(data any, gomplateEnabled bool) any {
	data = literalsource.Restore(data)
	if !gomplateEnabled {
		return data
	}
	return render.TemplateNumbers(data)
}
