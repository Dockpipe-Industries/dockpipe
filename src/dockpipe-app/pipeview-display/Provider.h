#pragma once
struct Registration;
extern "C" {
void NativeWindow(Registration*, const char*, int, int, int, int);
void NativeAction(Registration*, const char*);
void NativeSession(Registration*, const char*);
int NativePublish(Registration*, const char*, const char*);
int app_Provider(unsigned long, Registration*) noexcept;
}
