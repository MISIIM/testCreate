package panel

// FieldError یک خطای اعتبارسنجی است که به یک فیلد مشخص از فرم وصل می‌شود.
// قالب‌ها با fieldErr/firstErr دقیقاً کنار همان ورودی پیام را نشان می‌دهند و
// ورودی با aria-invalid و aria-describedby علامت می‌خورد؛ پیش از این همه خطاها
// به‌صورت یک نوار بالای فرم بودند و کاربر باید حدس می‌زد کدام فیلد اشتباه است.
type FieldError struct {
	Field string
	Msg   string
}

// Errors مجموعه خطاهای یک فرم است.
type Errors []FieldError

// Add یک خطا برای فیلد ثبت می‌کند (فقط اولین خطای هر فیلد).
func (e *Errors) Add(field, msg string) {
	for _, existing := range *e {
		if existing.Field == field {
			return
		}
	}
	*e = append(*e, FieldError{Field: field, Msg: msg})
}

// Empty آیا خطایی ثبت شده است؟
func (e Errors) Empty() bool { return len(e) == 0 }

// Has آیا برای این فیلد خطایی هست؟ (برای aria-invalid در قالب)
func (e Errors) Has(field string) bool {
	for _, fe := range e {
		if fe.Field == field {
			return true
		}
	}
	return false
}

// For پیام خطای یک فیلد را برمی‌گرداند (رشته خالی اگر نباشد).
func (e Errors) For(field string) string {
	for _, fe := range e {
		if fe.Field == field {
			return fe.Msg
		}
	}
	return ""
}

// First پیام اولین خطای ثبت‌شده است؛ برای نوار خلاصه بالای فرم.
func (e Errors) First() string {
	if len(e) == 0 {
		return ""
	}
	return e[0].Msg
}
