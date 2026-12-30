plugins {
    id("com.android.application")
}

android {
    namespace = "io.github.deskpulse.app"
    compileSdk = 35

    defaultConfig {
        applicationId = "io.github.deskpulse.app"
        minSdk = 28
        targetSdk = 35
        versionCode = 1
        versionName = "0.1.0"
    }

    buildTypes {
        release {
            isMinifyEnabled = false
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}
