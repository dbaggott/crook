plugins {
    id("com.android.application") version "9.5.3"
    id("org.jetbrains.kotlin.plugin.compose") version "2.5.0"
    id("org.jetbrains.kotlin.plugin.serialization") version "2.5.0"
    // Puts google-services.json, the Firebase project the app registers with, in the app.
    id("com.google.gms.google-services") version "4.6.0"
}

// Set only by .github/release-apk.sh, for a release's version.
val releaseVersionName = providers.environmentVariable("CROOK_VERSION_NAME")
val releaseVersionCode = providers.environmentVariable("CROOK_VERSION_CODE")
val keystore = providers.environmentVariable("CROOK_KEYSTORE")
val keystorePassword = providers.environmentVariable("CROOK_KEYSTORE_PASSWORD")

android {
    namespace = "app.dnbg.crook"
    compileSdk {
        version = release(37) { minorApiLevel = 2 }
    }
    defaultConfig {
        // Android ties updates to the id: a new one is another app, which every
        // phone installs again.
        applicationId = "app.dnbg.crook"
        // Notification buttons that need the phone unlocked came with 31.
        minSdk = 31
        targetSdk = 37
        versionCode = releaseVersionCode.map(String::toInt).getOrElse(1)
        versionName = releaseVersionName.getOrElse("dev")
    }
    signingConfigs {
        if (keystore.isPresent) {
            create("release") {
                storeFile = file(keystore.get())
                storePassword = keystorePassword.get()
                keyAlias = "crook"
                keyPassword = keystorePassword.get()
            }
        }
    }
    buildTypes {
        debug {
            // Installs beside the released app, whose signature differs.
            applicationIdSuffix = ".debug"
        }
        release {
            signingConfig = signingConfigs.findByName("release")
        }
    }
    buildFeatures {
        compose = true
    }
    testOptions {
        unitTests {
            isIncludeAndroidResources = true
            all {
                val examples = layout.projectDirectory.dir("../../protocol/examples")
                it.inputs.dir(examples).withPathSensitivity(PathSensitivity.RELATIVE)
                it.systemProperty("protocol.examples", examples.asFile.path)
                val layouts = layout.projectDirectory.dir("../card-layout")
                it.inputs.dir(layouts).withPathSensitivity(PathSensitivity.RELATIVE)
                it.systemProperty("card.layouts", layouts.asFile.path)
            }
        }
    }
}

dependencies {
    implementation(platform("androidx.compose:compose-bom:2026.12.00"))
    implementation("androidx.activity:activity-compose:1.13.0")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.lifecycle:lifecycle-process:2.11.1")
    implementation("androidx.lifecycle:lifecycle-runtime-compose:2.11.1")
    implementation("androidx.work:work-runtime:2.12.0")
    implementation("com.google.crypto.tink:tink-android:1.24.0")
    implementation("com.google.firebase:firebase-messaging:26.0.3")
    implementation("com.squareup.okhttp3:okhttp:5.5.1")
    constraints {
        implementation("androidx.fragment:fragment:1.9.2") {
            because("Firebase brings a version that breaks the activity's permission request")
        }
    }
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.11.0")
    implementation("org.jetbrains.kotlinx:kotlinx-serialization-json:1.13.0")

    testImplementation(platform("androidx.compose:compose-bom:2026.12.00"))
    testImplementation("androidx.compose.ui:ui-test-junit4")
    testImplementation("androidx.work:work-testing:2.12.0")
    testImplementation("com.squareup.okhttp3:mockwebserver3:5.5.1")
    testImplementation("junit:junit:4.13.2")
    testImplementation("org.robolectric:robolectric:4.18.1")
    debugImplementation("androidx.compose.ui:ui-test-manifest")
}
